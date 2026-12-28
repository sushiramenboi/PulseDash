package dashboard

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"pulsedash/internal/collect"
	"pulsedash/internal/config"
	"pulsedash/internal/host"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/source"
)

//go:embed probe.py
var probe string

type container struct {
	ID, Name, State, Health, Service string
	Ports                            []model.Port
	CPU                              float64
	Memory                           uint64
}
type database struct {
	Name, Engine string
	Ready        bool
	Latency      float64
	Counts       []int
}
type remoteSample struct {
	Platform                  string
	SystemDrive               string
	Listeners                 *[]listener
	ListenerIssue             string
	Host                      *model.Host
	Info                      extra
	Links                     []source.Link
	Baseline                  []source.Link
	Elapsed                   float64
	Dir                       *listing
	Ping                      *reach
	DockerChecked             bool
	DockerEngine, DockerError string
	Containers                []container
	DB                        []database
	Logs                      [][2]string
}
type action struct{ Kind, ID, Name, Verb string }

func script(p Profile, mode, rel string, a action, once bool) string {
	if mode == "files" {
		rel = filepath.ToSlash(rel)
	}
	// Deliberately project only what this collector needs. URLs, dependencies,
	// local password variables and client paths never go over SSH.
	checks := map[string]any{"docker": p.dockerEnabled(), "engine": p.DockerEngine, "auto": p.servicesEnabled(), "active_engine": p.engineTag, "containers": p.Checks.Containers, "logs": p.Checks.Logs, "databases": p.Checks.Databases}
	req := map[string]any{"root": p.Directory, "rel": rel, "checks": checks, "services": p.Services, "ping": p.Ping, "mode": mode, "verb": a.Verb, "item": a.ID, "kind": a.Kind, "once": once}
	data, _ := json.Marshal(req)
	body := probe
	if p.Platform == "windows" {
		// PowerShell -Command - needs an empty line to execute the block over stdin.
		body = strings.TrimRight(windowsProbe, "\r\n") + "\n\n"
	}
	return strings.Replace(body, "__PROFILE__", base64.StdEncoding.EncodeToString(data), 1)
}
func remoteCmd(ctx context.Context, p Profile, mode, rel string, a action, once bool) *exec.Cmd {
	c := exec.CommandContext(ctx, "ssh", append(sshArgs(p, true), collectorCommand(p)...)...)
	c.Stdin = strings.NewReader(script(p, mode, rel, a, once))
	c.WaitDelay = time.Second
	return c
}
func remoteLoop(parent context.Context, p Profile, send sender, once bool) {
	if parent.Err() != nil && p.live != nil {
		p.live.stop()
		return
	}
	for parent.Err() == nil {
		var fault string
		if p.Platform == "" {
			detected, e := detectPlatform(parent, p, false)
			if e != nil {
				fault = e.Error()
			} else {
				p = detected
			}
		}
		if fault == "" {
			fault = session(parent, p, send, once)
			p.live = nil
		}
		if fault == "" || parent.Err() != nil || !send(update{fault: fault}) || once {
			return
		}
		select {
		case <-parent.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
}
func session(parent context.Context, p Profile, send sender, once bool) string {
	live := p.live
	if live == nil {
		var err error
		live, err = startSSH(parent, p, once, false)
		if err != nil {
			return "OpenSSH unavailable"
		}
	}
	defer live.stop()
	ctx, c, cancel, scan := live.ctx, live.command, live.cancel, live.scanner
	watch := time.AfterFunc(35*time.Second, cancel)
	defer watch.Stop()
	count := 0
	if live.first != nil {
		if !send(update{remote: live.first}) {
			return ""
		}
		count++
	}
	for scan.Scan() {
		var v remoteSample
		if json.Unmarshal(scan.Bytes(), &v) != nil || v.Host == nil || v.Host.MemoryTotal == 0 {
			cancel()
			_ = c.Wait()
			return "Invalid SSH sample · check host OS and login shell"
		}
		count++
		watch.Reset(20 * time.Second)
		if v.Platform != "" && v.Platform != p.Platform {
			return "Unexpected SSH platform · check Server OS"
		}
		v.Platform = p.Platform
		if !send(update{remote: &v}) {
			cancel()
			break
		}
	}
	err := c.Wait()
	if once && count > 0 && err == nil {
		return ""
	}
	if ctx.Err() != nil {
		return "No fresh samples · SSH timed out"
	}
	if count == 0 {
		return "SSH unavailable · check login, host key and " + runtimeLabel(p.Platform)
	}
	return "SSH disconnected · retrying"
}

func (n *node) remoteData(v remoteSample, at time.Time) {
	if n.last.IsZero() || n.fault != "" {
		n.event(model.Info, "ssh", "Connected to "+n.name(), at)
	}
	n.fault = ""
	n.last = at
	if v.Platform != "" {
		n.profile.Platform = v.Platform
		if v.Platform == "windows" && n.profile.Directory == "/" && len(v.SystemDrive) == 2 && remoteAbsolute(v.SystemDrive+"/", "windows") {
			n.profile.Directory = v.SystemDrive + "\\"
		}
	}
	if v.Listeners != nil {
		n.inventory = inventory{*v.Listeners, clean(v.ListenerIssue)}
	}
	v.Info.OS = clean(v.Info.OS)
	v.Info.Temp = clean(v.Info.Temp)
	v.Info.Load = clean(v.Info.Load)
	for i := range v.Info.Processes {
		v.Info.Processes[i].Name = clean(v.Info.Processes[i].Name)
	}
	for i := range v.Info.Services {
		s := &v.Info.Services[i]
		s.Name = clean(s.Name)
		s.State = clean(s.State)
	}
	if v.Dir != nil {
		sanitizeList(v.Dir, ".")
	}
	if v.Ping != nil {
		v.Ping.RTT = clean(v.Ping.RTT)
		v.Ping.Loss = clean(v.Ping.Loss)
	}
	links := validLinks(v.Links)
	if len(v.Baseline) > 0 && v.Elapsed >= 0.05 && v.Elapsed <= 6 {
		before := at.Add(-time.Duration(v.Elapsed * float64(time.Second)))
		if before.After(n.net.At) {
			n.net.Add(source.Frame{At: before, Links: validLinks(v.Baseline)})
		}
	}
	n.apply(update{info: &v.Info, dir: v.Dir, ping: v.Ping, network: &source.Frame{At: at, Links: links}}, at)
	h := *v.Host
	h.Receive = -1
	h.Send = -1
	if t := n.net.Current(); t != nil && t.Latest.Valid() {
		h.Receive = t.Latest.Down() * 125000
		h.Send = t.Latest.Up() * 125000
	}
	r := host.Reading(h, at)
	r.Local = false
	r.ValidFor = 8 * time.Second
	b := model.Batch{Readings: []model.Reading{r}}
	for _, d := range v.DB {
		idx := slices.IndexFunc(n.profile.Checks.Databases, func(cfg config.Database) bool { return d.Name == cfg.Name && d.Engine == cfg.Engine })
		if idx < 0 {
			continue
		}
		db := &model.Database{Engine: d.Engine}
		r := model.Reading{Name: d.Name, Kind: "db", DB: db, Latency: d.Latency, State: model.Down, Detail: "No protocol greeting", ValidFor: 65 * time.Second}
		if d.Ready {
			r.State = model.OK
			r.Detail = "Protocol ready"
			if len(d.Counts) == 3 {
				db.Authenticated = true
				db.Sessions = d.Counts[0]
				db.Active = d.Counts[1]
				db.Waiting = d.Counts[2]
				r.Detail = fmt.Sprintf("%d sessions · %d active · %d lock waits", db.Sessions, db.Active, db.Waiting)
				if db.Waiting > 0 {
					r.State = model.Slow
				}
			} else if n.profile.Checks.Databases[idx].User != "" {
				r.State = model.Unknown
				r.Detail = "Greeting OK · session query unavailable"
			}
		}
		b.Readings = append(b.Readings, r)
	}
	for _, pair := range v.Logs {
		if !slices.ContainsFunc(n.profile.Checks.Logs, func(l config.Log) bool { return l.Name == pair[0] }) {
			continue
		}
		b.Events = append(b.Events, collect.FilterLog(pair[0], pair[1]))
	}
	n.engine.Apply(b, at)
	if v.DockerChecked && n.profile.dockerEnabled() {
		b = model.Batch{Docker: true}
		if v.Containers == nil {
			reason := clean(v.DockerError)
			if reason == "" {
				reason = "Docker unavailable or permission denied"
			}
			b.Readings = []model.Reading{{Name: "docker", Kind: "docker", State: model.Unknown, Detail: reason}}
		} else {
			for _, c := range v.Containers {
				if !config.ContainerName(c.Name) || !safeID.MatchString(c.ID) {
					continue
				}
				r := model.Reading{Name: "docker/" + c.Name, Kind: "docker", Detail: clean(c.State), State: model.OK, ValidFor: 18 * time.Second, Container: &model.Container{Service: model.ImageHint(c.Service), Ports: model.Ports(c.Ports), Engine: clean(v.DockerEngine), Running: c.State == "running", ID: c.ID, Health: clean(c.Health), Memory: c.Memory, CPU: c.CPU}}
				if c.State != "running" {
					r.State = model.Down
				} else if c.Health == "unhealthy" {
					r.State = model.Down
					r.Detail = "Health check failed"
				} else if c.CPU < 0 {
					r.State = model.Unknown
					r.Detail = "Running · stats unavailable"
				}
				b.Readings = append(b.Readings, r)
			}
			for _, name := range n.profile.Checks.Containers {
				if !slices.ContainsFunc(b.Readings, func(r model.Reading) bool { return r.Name == "docker/"+name }) {
					b.Readings = append(b.Readings, model.Reading{Name: "docker/" + name, Kind: "docker", State: model.Down, Detail: "Expected container missing"})
				}
			}
			if len(b.Readings) == 0 {
				b.Readings = []model.Reading{{Name: "docker", Kind: "docker", State: model.OK, Detail: "No containers"}}
			}
		}
		n.engine.Apply(b, at)
	}
}

func validLinks(links []source.Link) []source.Link {
	links = slices.DeleteFunc(links, func(l source.Link) bool { return !source.ValidName(l.Name) })
	source.Sort(links)
	return links
}

func sanitizeList(v *listing, want string) {
	v.Rel = want
	v.Problem = clean(v.Problem)
	v.Entries = slices.DeleteFunc(v.Entries, func(e entry) bool {
		return strings.Contains(e.Name, "/") || e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsRune(e.Name, 0)
	})
	for i := range v.Entries {
		v.Entries[i].Mode = clean(v.Entries[i].Mode)
	}
	orderFiles(v)
}
func browse(ctx context.Context, p Profile, rel string) listing {
	if p.SSH == "" {
		return localFiles(p.Directory, rel)
	}
	var v listing
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, e := output(remoteCmd(ctx, p, "files", rel, action{}, true))
	if e != nil || json.Unmarshal(out, &v) != nil {
		return listing{Rel: rel, Problem: "SSH directory unavailable"}
	}
	sanitizeList(&v, rel)
	return v
}
func allowedAction(p Profile, a action) bool {
	if !slices.Contains([]string{"start", "stop", "restart"}, a.Verb) {
		return false
	}
	if a.Kind == "docker" {
		return p.dockerEnabled() && safeID.MatchString(a.ID)
	}
	if p.SSH != "" && p.Platform == "darwin" {
		return false
	}
	return a.Kind == "service" && unit.MatchString(a.ID) && slices.Contains(p.Services, a.ID) && (p.SSH != "" || runtime.GOOS == "linux" || runtime.GOOS == "windows")
}
func perform(ctx context.Context, p Profile, a action) error {
	if !allowedAction(p, a) {
		return errors.New("action unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if p.SSH != "" {
		data, e := output(remoteCmd(ctx, p, "action", ".", a, true))
		if e != nil || strings.TrimSpace(string(data)) != "ok" {
			return errors.New("SSH action unconfirmed")
		}
		return nil
	}
	if a.Kind == "docker" {
		return collect.ChangeContainer(ctx, a.ID, a.Verb, p.engineTag)
	}
	if runtime.GOOS == "windows" {
		req := Profile{Platform: "windows", Services: p.Services}
		args := collectorCommand(req)
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Stdin = strings.NewReader(script(req, "action", ".", a, true))
		b, err := output(cmd)
		if err != nil || strings.TrimSpace(string(b)) != "ok" {
			return errors.New("Windows service action unconfirmed")
		}
		return nil
	}
	name := strings.TrimSuffix(a.ID, ".service") + ".service"
	_, err := output(exec.CommandContext(ctx, "systemctl", "--no-ask-password", a.Verb, "--", name))
	return err
}

func relativeChild(l listing, idx int) string {
	if idx < 0 || idx >= len(l.Entries) {
		return ""
	}
	e := l.Entries[idx]
	if !e.Directory || e.Link || filepath.Base(e.Name) != e.Name || e.Name == ".." || e.Name == "." {
		return ""
	}
	rel := filepath.Join(l.Rel, e.Name)
	if filepath.IsLocal(rel) {
		return rel
	}
	return ""
}
