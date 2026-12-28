package dashboard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"pulsedash/internal/config"
)

// Profile files contain connection settings only. Passwords and passphrases
// go directly to OpenSSH on the controlling terminal.
type login struct {
	Platform     string `json:"platform,omitempty"`
	Name         string `json:"name"`
	SSH          string `json:"ssh"`
	Port         int    `json:"port,omitempty"`
	Auth         string `json:"auth,omitempty"`
	IdentityFile string `json:"identity_file,omitempty"`
	Directory    string `json:"directory,omitempty"`
	Discovery    string `json:"discovery,omitempty"`
	DockerEngine string `json:"docker_engine,omitempty"`
	URL          string `json:"url,omitempty"`
}

func (l login) profile() Profile {
	p := Profile{Platform: l.Platform, Name: l.Name, SSH: l.SSH, Port: l.Port, Auth: l.Auth, IdentityFile: l.IdentityFile, Directory: l.Directory, Discovery: l.Discovery, DockerEngine: l.DockerEngine}
	if l.URL != "" {
		p.Checks.Targets = []config.Target{{Name: "website", URL: l.URL}}
	}
	return p
}

func validDestination(s string) bool {
	if target.MatchString(s) {
		return true
	}
	user, host, ok := strings.Cut(s, "@")
	if !ok {
		host = s
	} else if !target.MatchString(user + "@example") {
		return false
	}
	return net.ParseIP(host) != nil
}
func (p *Profile) checkLogin() error {
	if !slices.Contains([]string{"", "auto", "services", "docker", "off"}, p.Discovery) {
		return errors.New("discovery must be auto, services, docker or off")
	}
	if !slices.Contains([]string{"", "auto", "user", "system"}, p.DockerEngine) {
		return errors.New("choose auto, user or system Docker")
	}
	if p.Port < 0 || p.Port > 65535 {
		return errors.New("invalid SSH port")
	}
	if p.SSH == "" && (p.Port != 0 || p.Auth != "" || p.IdentityFile != "") {
		return errors.New("SSH options need a destination")
	}
	if !slices.Contains([]string{"", "auto", "key", "password"}, p.Auth) {
		return errors.New("choose auto, key or password")
	}
	if s := p.IdentityFile; s != "" {
		if (!filepath.IsAbs(s) && !strings.HasPrefix(s, "~/")) || strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.Contains(s, "%") || len(s) > 1024 {
			return errors.New("use an absolute path or ~/ for the key file")
		}
		if p.Auth == "password" {
			return errors.New("remove the key path for password login")
		}
	}
	return nil
}

func (p Profile) dockerEnabled() bool {
	return p.Checks.Docker || p.Discovery != "off" && p.Discovery != "services"
}
func (p Profile) servicesEnabled() bool { return p.Discovery != "off" && p.Discovery != "docker" }

func (l login) validate() error {
	if l.SSH == "" {
		return errors.New("enter a host, IP address or SSH alias")
	}
	if strings.EqualFold(l.Name, hostname()) || slices.Contains([]string{"local", "all", "demo", "connect", "servers"}, strings.ToLower(l.Name)) {
		return errors.New("choose a different server name")
	}
	p := l.profile()
	if len(l.Directory) > 1024 || strings.IndexFunc(l.Directory, unicode.IsControl) >= 0 {
		return errors.New("invalid directory")
	}
	return p.validate("/")
}

type serverBook struct {
	Saved    []login `json:"servers"`
	aliases  []login
	file     string
	original []byte
}

func (b *serverBook) profiles() []Profile {
	var out []Profile
	seen := map[string]bool{strings.ToLower(hostname()): true}
	for _, list := range [][]login{b.Saved, b.aliases} {
		for _, l := range list {
			key := strings.ToLower(l.Name)
			if !seen[key] {
				out = append(out, l.profile())
				seen[key] = true
			}
		}
	}
	return out
}

// Only enumerate literal Host labels. OpenSSH resolves paths, includes,
// defaults and actual destinations when the user chooses one.
func readAliases(r io.Reader) []login {
	scan := bufio.NewScanner(io.LimitReader(r, 1<<20))
	var out []login
	for scan.Scan() && len(out) < 256 {
		line, _, _ := strings.Cut(scan.Text(), "#")
		fields := strings.Fields(strings.Replace(line, "=", " ", 1))
		if len(fields) < 2 || !strings.EqualFold(fields[0], "host") {
			continue
		}
		for _, s := range fields[1:] {
			s = strings.Trim(s, "\"'")
			if label.MatchString(s) && target.MatchString(s) {
				out = append(out, login{Name: s, SSH: s})
			}
		}
	}
	return out
}
func loadBook() (*serverBook, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		root = filepath.Join(home, ".config")
	}
	b := &serverBook{file: filepath.Join(root, "pulsedash", "servers.json")}
	if f, e := os.Open(filepath.Join(home, ".ssh", "config")); e == nil {
		b.aliases = readAliases(f)
		f.Close()
	}
	st, e := os.Lstat(b.file)
	if errors.Is(e, os.ErrNotExist) {
		return b, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > 256<<10 {
		return nil, errors.New("cannot read the saved server list")
	}
	b.original, e = os.ReadFile(b.file)
	if e != nil {
		return nil, e
	}
	d := json.NewDecoder(bytes.NewReader(b.original))
	d.DisallowUnknownFields()
	if d.Decode(b) != nil || d.Decode(new(any)) != io.EOF || len(b.Saved) > 11 {
		return nil, errors.New("invalid PulseDash server list")
	}
	seen := map[string]bool{}
	for i, l := range b.Saved {
		key := strings.ToLower(l.Name)
		if l.validate() != nil || seen[key] {
			return nil, fmt.Errorf("invalid or duplicate saved profile %d", i+1)
		}
		seen[key] = true
	}
	return b, nil
}
func (b *serverBook) change(old string, item *login) error {
	next := slices.Clone(b.Saved)
	i := slices.IndexFunc(next, func(l login) bool { return l.Name == old })
	if old != "" && i < 0 {
		return errors.New("only saved profiles can be removed")
	}
	if item != nil {
		if e := item.validate(); e != nil {
			return e
		}
		for j, l := range next {
			if j != i && strings.EqualFold(l.Name, item.Name) {
				return errors.New("name already saved")
			}
		}
		if i < 0 {
			next = append(next, *item)
		} else {
			next[i] = *item
		}
	} else if i >= 0 {
		next = slices.Delete(next, i, i+1)
	} else {
		return errors.New("select a saved server")
	}
	if len(next) > 11 {
		return errors.New("limit of 11 saved servers reached")
	}
	dir := filepath.Dir(b.file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(serverBook{Saved: next}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.CreateTemp(dir, ".profiles-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if st, e := os.Lstat(b.file); e == nil && !st.Mode().IsRegular() {
		return errors.New("server list path changed")
	}
	current, e := os.ReadFile(b.file)
	if e != nil && !errors.Is(e, os.ErrNotExist) || !bytes.Equal(current, b.original) {
		return errors.New("server list changed, reopen PulseDash")
	}
	if err = os.Rename(f.Name(), b.file); err != nil {
		return err
	}
	b.Saved = next
	b.original = data
	return nil
}
