// Package dashboard owns the unified terminal. Only an explicitly supplied
// profile can enable remote collection. Automatic inventory is passive except
// for read-only queries to a local Docker daemon.
package dashboard

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"pulsedash/internal/config"
	"pulsedash/internal/netprobe/source"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

const Version = "1.2.0"
const help = `PulseDash  /  PulseCLI + NetScope
  pulse                          Choose a host or add an SSH login
  pulse local                    Monitor this computer immediately
  pulse NAME / pulse connect NAME   Open a saved server or SSH alias
  pulse servers                  List saved profiles and SSH aliases offline
  pulse --no-discovery            Skip automatic Docker and service inventory
  pulse demo                     Offline, four simulated machines
  pulse dashboard [URL ...]      Add HTTP checks from this computer
  pulse --ssh home=user@host     Add a Mac, Linux or Windows host via SSH
  pulse --fleet fleet.json       Monitor every profile in a trusted file
  pulse servers --fleet FILE     List profiles without connecting
  pulse validate --fleet FILE    Check settings without connecting

  --host NAME                    Initial selection (not a monitoring filter)
  --config FILE                  PulseCLI JSON for this computer
  --url NAME=URL                 Additional local HTTP check (repeatable)
  --dir DIR                      Local file browser root (default current directory)
  --interface NAME               Pin a local interface
  --service NAME                 Local service name (repeatable)
  --ping HOST                    Explicit local ICMP target (optional)
  --log NAME=PATH                Follow new lines in a local file
  --docker                       Read the local Docker socket
  --container NAME               Limit Docker to named containers (repeatable)
  --docker-log NAME              Tail a local container
  --postgres / --mysql           Local protocol checks
  --allow-actions                Enable confirmed container/service changes
  --once / --json                Print one screen or fleet snapshot and exit
  --demo / --no-color            Offline fixtures / plain text
  --width 132 --height 36        Snapshot dimensions
  --version                      Print version

  pulse classic --help           PulseCLI investigations, recording and replay
  pulse net --help               NetScope history, interfaces and reports
  pulse lab                      In-memory HTTP incident exercise

Press ? inside the dashboard. Connections start only after selection. S returns to the selector.`

type Profile struct {
	Name               string `json:"name"`
	SSH                string `json:"ssh,omitempty"`
	Port               int    `json:"port,omitempty"`
	Auth               string `json:"auth,omitempty"`
	IdentityFile       string `json:"identity_file,omitempty"`
	Discovery          string `json:"discovery,omitempty"`
	DockerEngine       string `json:"docker_engine,omitempty"`
	Platform           string `json:"platform,omitempty"`
	control, engineTag string
	live               *liveSSH
	Directory          string        `json:"directory,omitempty"`
	Interface          string        `json:"interface,omitempty"`
	Services           []string      `json:"services,omitempty"`
	Ping               string        `json:"ping,omitempty"`
	Checks             config.Config `json:"checks,omitempty"`
}
type Fleet struct {
	Hosts []Profile `json:"hosts"`
}
type options struct {
	hosts                            []Profile
	selected, page, width, height    int
	demo, color, once, asJSON, allow bool
	command                          string
	picker, skipDiscovery, login     bool
	direct                           string
}
type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

var label = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$")
var target = regexp.MustCompile("^(?:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,47}@)?[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}$")
var unit = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9@_.-]{0,99}$")
var safeID = regexp.MustCompile("^[a-f0-9]{12,64}$")

func (p *Profile) validate(base string) error {
	if !label.MatchString(p.Name) {
		return errors.New("invalid host label")
	}
	if p.Platform == "macos" {
		p.Platform = "darwin"
	}
	if p.Platform == "auto" {
		p.Platform = ""
	}
	if p.Platform != "" && (p.SSH == "" || !slices.Contains([]string{"darwin", "linux", "windows"}, p.Platform)) {
		return errors.New("remote platform must be auto, macos, linux or windows")
	}
	if p.SSH != "" && !validDestination(p.SSH) {
		return errors.New("use an OpenSSH alias, hostname, or user@host")
	}
	if err := p.checkLogin(); err != nil {
		return err
	}
	if p.Interface != "" && !source.ValidName(p.Interface) {
		return errors.New("invalid interface")
	}
	if len(p.Services) > 12 {
		return errors.New("limit services to 12 per host")
	}
	seen := map[string]bool{}
	for _, s := range p.Services {
		if !unit.MatchString(s) || seen[s] {
			return errors.New("invalid or duplicate service name")
		}
		seen[s] = true
	}
	if p.Ping != "" && (!target.MatchString(p.Ping) || strings.Contains(p.Ping, "@")) {
		return errors.New("invalid ICMP target")
	}
	if strings.ContainsAny(p.Directory, "\x00\r\n") {
		return errors.New("invalid directory")
	}
	if p.SSH == "" {
		if !filepath.IsAbs(p.Directory) {
			p.Directory = filepath.Join(base, p.Directory)
		}
		for i, l := range p.Checks.Logs {
			if l.Path != "" && !filepath.IsAbs(l.Path) {
				p.Checks.Logs[i].Path = filepath.Join(base, l.Path)
			}
		}
	} else {
		if p.Directory == "" {
			p.Directory = "/"
		}
		if !remoteAbsolute(p.Directory, p.Platform) {
			return errors.New("use an absolute remote directory for the target OS")
		}
		if len(p.Checks.DockerLogs) > 0 {
			return errors.New("docker_logs requires local Docker, use absolute log paths on SSH hosts")
		}
		for _, l := range p.Checks.Logs {
			if !remoteAbsolute(l.Path, p.Platform) || l.Path == "/" {
				return errors.New("remote logs require absolute paths for the target OS")
			}
		}
		for _, d := range p.Checks.Databases {
			if d.PasswordEnv != "" {
				return errors.New("remote credentials stay on the server, omit password_env")
			}
		}
		for _, t := range p.Checks.Targets {
			if t.Local() {
				return errors.New("HTTP probes run on this computer, use a reachable URL for remote profiles")
			}
		}
	}
	return p.Checks.Validate()
}

// Parse according to the server OS, independently of the client's path rules.
// UNC, device and drive-relative paths cannot be local inventory roots.
func remoteAbsolute(name, platform string) bool {
	if strings.ContainsAny(name, "\x00\r\n") || strings.HasPrefix(name, "//") {
		return false
	}
	if name == "/" {
		return true
	}
	if strings.HasPrefix(name, "/") {
		return platform != "windows"
	}
	if platform == "linux" || platform == "darwin" || len(name) < 3 || name[1] != ':' || !strings.ContainsRune("/\\", rune(name[2])) {
		return false
	}
	if !(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z') || strings.ContainsAny(name[2:], ":*?\"<>|") {
		return false
	}
	for _, part := range strings.Split(strings.ReplaceAll(name[3:], "\\", "/"), "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func readFleet(path string) ([]Profile, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot read fleet file")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256<<10 {
		return nil, errors.New("fleet must be a regular file under 256 KiB")
	}
	var fleet Fleet
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return nil, errors.New("cannot read fleet file")
	}
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.DisallowUnknownFields()
	if d.Decode(&fleet) != nil || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid fleet JSON or unknown field")
	}
	// Preserve an explicit docker:false in older fleet files.
	var raw struct {
		Hosts []struct{ Checks struct{ Docker *bool } }
	}
	if json.Unmarshal(data, &raw) == nil && len(raw.Hosts) == len(fleet.Hosts) {
		for i, r := range raw.Hosts {
			if r.Checks.Docker != nil && !*r.Checks.Docker && fleet.Hosts[i].Discovery == "" {
				fleet.Hosts[i].Discovery = "services"
			}
		}
	}
	return fleet.Hosts, nil
}
func hostname() string {
	if runtime.GOOS == "darwin" {
		return "MacBook"
	}
	return "Local"
}
func parse(args []string) (o options, err error) {
	var p Profile
	p.Name = hostname()
	var ssh, urls, logs, containers, dlogs, services list
	var cfg, fleet, initial string
	var noColor, pg, my, docker bool
	o.page = 1
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") && !strings.Contains(args[0], "://") {
		o.command, args = args[0], args[1:]
		switch o.command {
		case "dashboard", "servers", "validate", "local":
		case "connect":
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				o.direct, args = args[0], args[1:]
			}
		case "demo":
			o.demo = true
		case "system":
			o.page = 2
		case "network":
			o.page = 3
		case "docker":
			o.page = 4
			docker = true
		case "web":
			o.page = 5
		case "db":
			o.page = 6
		case "processes":
			o.page = 7
		case "logs":
			o.page = 8
		case "files":
			o.page = 9
		default:
			o.direct = o.command
			o.command = "connect"
		}
	}
	fs := flag.NewFlagSet("pulse", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for key, dest := range map[string]*list{"ssh": &ssh, "url": &urls, "log": &logs, "container": &containers, "docker-log": &dlogs, "service": &services} {
		fs.Var(dest, key, "")
	}
	for key, dest := range map[string]*string{"config": &cfg, "fleet": &fleet, "host": &initial, "dir": &p.Directory, "interface": &p.Interface, "ping": &p.Ping} {
		fs.StringVar(dest, key, "", "")
	}
	for key, dest := range map[string]*bool{"no-discovery": &o.skipDiscovery, "demo": &o.demo, "no-color": &noColor, "once": &o.once, "json": &o.asJSON, "allow-actions": &o.allow, "postgres": &pg, "mysql": &my, "docker": &docker} {
		fs.BoolVar(dest, key, *dest, "")
	}
	fs.IntVar(&o.width, "width", 132, "")
	fs.IntVar(&o.height, "height", 36, "")
	var positional []string
	for len(args) > 0 && strings.Contains(args[0], "://") && !strings.HasPrefix(args[0], "-") {
		positional = append(positional, args[0])
		args = args[1:]
	}
	if fs.Parse(args) != nil {
		return o, errors.New("invalid arguments, see --help")
	}
	positional = append(positional, fs.Args()...)
	if o.command == "demo" && !o.demo {
		return o, errors.New("cannot turn off demo in demo mode")
	}
	if o.width < 60 || o.width > 240 || o.height < 16 || o.height > 100 {
		return o, errors.New("snapshot size must be 60–240 columns and 16–100 lines")
	}
	_, plain := os.LookupEnv("NO_COLOR")
	o.color = !plain && !noColor
	cwd, err := os.Getwd()
	if err != nil {
		return o, err
	}
	base := cwd
	local := cfg != "" || docker || pg || my || p.Directory != "" || p.Interface != "" || p.Ping != "" || len(services)+len(urls)+len(logs)+len(containers)+len(dlogs)+len(positional) > 0
	o.login = len(ssh) > 0 || o.direct != ""
	o.picker = (o.command == "" || o.command == "connect") && !local && !o.demo && fleet == "" && len(ssh) == 0 && initial == ""
	if o.command == "connect" && !o.picker {
		return o, errors.New("use a saved name alone or use --fleet / --ssh")
	}
	switch {
	case o.command == "connect" && o.direct != "" || o.command == "servers" && !local && fleet == "" && len(ssh) == 0 && !o.demo:
		book, err := loadBook()
		if err != nil {
			return o, err
		}
		o.hosts = []Profile{p}
		o.hosts = append(o.hosts, book.profiles()...)
		if o.direct != "" {
			found := false
			for _, v := range o.hosts {
				if strings.EqualFold(v.Name, o.direct) {
					o.hosts = []Profile{v}
					found = true
					break
				}
			}
			if !found {
				return o, errors.New("unknown server, run ./pulse servers or ./pulse to add one")
			}
			o.picker = false
		}
	case o.demo:
		if local || fleet != "" || len(ssh) > 0 || o.allow {
			return o, errors.New("demo cannot be combined with live sources or actions")
		}
		o.hosts = demoProfiles()
	case fleet != "":
		if local || len(ssh) > 0 {
			return o, errors.New("put all sources inside the fleet file")
		}
		o.hosts, err = readFleet(fleet)
		if err != nil {
			return o, err
		}
		full, err := filepath.Abs(fleet)
		if err != nil {
			return o, err
		}
		base = filepath.Dir(full)
	default:
		if cfg != "" {
			full, err := filepath.Abs(cfg)
			if err != nil {
				return o, err
			}
			p.Checks, err = config.Read(full)
			if err != nil {
				return o, err
			}
		}
		c := &p.Checks
		p.Services = services
		for _, x := range urls {
			n, u, ok := strings.Cut(x, "=")
			if !ok {
				return o, errors.New("use --url NAME=URL")
			}
			c.Targets = append(c.Targets, config.Target{Name: n, URL: u})
		}
		for _, x := range positional {
			n := "site"
			u, e := url.Parse(x)
			if e == nil && label.MatchString(u.Hostname()) && net.ParseIP(u.Hostname()) == nil {
				n = u.Hostname()
			}
			baseName := n
			for i := 2; ; i++ {
				dup := false
				for _, t := range c.Targets {
					if t.Name == n {
						dup = true
						break
					}
				}
				if !dup {
					break
				}
				n = fmt.Sprintf("%s-%d", baseName, i)
			}
			c.Targets = append(c.Targets, config.Target{Name: n, URL: x})
		}
		for _, x := range logs {
			n, f, ok := strings.Cut(x, "=")
			if !ok {
				return o, errors.New("use --log NAME=FILE")
			}
			c.Logs = append(c.Logs, config.Log{Name: n, Path: f})
		}
		if pg {
			c.Databases = append(c.Databases, config.Database{Name: "postgres", Engine: "postgres"})
		}
		if my {
			c.Databases = append(c.Databases, config.Database{Name: "mysql", Engine: "mysql"})
		}
		if !docker && !c.Docker && len(containers) == 0 {
			containers = append(containers, dlogs...)
		}
		c.Docker = c.Docker || docker || len(containers)+len(dlogs) > 0
		c.Containers = append(c.Containers, containers...)
		c.DockerLogs = append(c.DockerLogs, dlogs...)
		o.hosts = []Profile{p}
		for _, s := range ssh {
			n, d, ok := strings.Cut(s, "=")
			if !ok || d == "" {
				return o, errors.New("use --ssh NAME=alias or NAME=user@host")
			}
			o.hosts = append(o.hosts, Profile{Name: n, SSH: d})
		}
		if len(ssh) > 0 && initial == "" {
			initial = o.hosts[1].Name
		}
	}
	if len(o.hosts) == 0 || len(o.hosts) > 12 && o.command != "servers" {
		return o, errors.New("choose 1–12 hosts")
	}
	seen := map[string]bool{}
	for i := range o.hosts {
		h := &o.hosts[i]
		if o.skipDiscovery {
			h.Discovery = "off"
		}
		if seen[h.Name] {
			return o, errors.New("duplicate host name")
		}
		if err := h.validate(base); err != nil {
			return o, fmt.Errorf("host %d: %w", i+1, err)
		}
		seen[h.Name] = true
		if h.Name == initial {
			o.selected = i
		}
	}
	if initial != "" && !seen[initial] {
		return o, errors.New("selected host is not configured")
	}
	return o, nil
}
