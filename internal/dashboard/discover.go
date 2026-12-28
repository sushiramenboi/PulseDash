package dashboard

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"pulsedash/internal/model"
)

// All candidates come from local metadata on the selected machine. A
// listener is evidence of a possible service, not a successful health check.
type listener struct {
	Port        int
	Bind, Owner string
}
type inventory struct {
	Listeners     []listener
	ListenerIssue string
}
type candidate struct {
	Kind   string `json:"kind"`
	Engine string `json:"protocol"`
	Name   string `json:"service"`
	Port   int    `json:"port,omitempty"`
	Bind   string `json:"scope"`
}

func (s candidate) ip() string {
	if s.Bind == "v6" {
		return "::1"
	}
	return "127.0.0.1"
}
func (s candidate) address() string {
	if s.Port == 0 {
		return s.Engine
	}
	if s.Bind == "internal" {
		return fmt.Sprintf("%s :%d", s.Engine, s.Port)
	}
	if s.Bind == "bound" {
		return fmt.Sprintf("%s :%d", s.Name, s.Port)
	}
	addr := net.JoinHostPort(s.ip(), strconv.Itoa(s.Port))
	if s.Kind == "web" {
		return s.Engine + "://" + addr + "/"
	}
	return s.Engine + " " + addr
}
func (s candidate) summary(c paint, w int) string {
	state := "Suggested"
	if s.Bind == "internal" {
		state = "Internal"
	} else if s.Port == 0 {
		state = "Process"
	} else if s.Bind == "bound" {
		state = "Bound"
	}
	title := s.Name
	if s.Kind == "db" {
		title = s.Engine
	}
	if s.Port > 0 {
		title += fmt.Sprintf(" :%d", s.Port)
	}
	if w < 28 && s.Port > 0 {
		title = fmt.Sprintf("%s:%d", s.Engine, s.Port)
		if w < 24 && state == "Suggested" {
			state = "Found"
		}
	}
	return pair(title, c.fg(amber, state), w)
}
func (s candidate) detail(c paint, w int) string {
	source := s.Name
	if s.Bind == "internal" {
		source += " · internal only"
	} else if s.Bind == "bound" {
		source += " · specific address"
	} else if s.Port == 0 {
		source += " · no published port"
	} else {
		source += " · Enter to check"
	}
	return fit(s.address(), min(36, w/2)) + c.fg(amber, source)
}
func bindScope(addr string) string {
	switch strings.Trim(addr, "[]") {
	case "*", "", "0.0.0.0", "127.0.0.1":
		return "v4"
	case "::", "::1":
		return "v6"
	default:
		return "bound"
	}
}
func macListeners(raw string) []listener {
	var out []listener
	var name string
	for _, line := range strings.Split(raw, "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'c':
			name = clean(line[1:])
		case 'n':
			host, port, found := strings.Cut(line[1:], ":")
			if i := strings.LastIndexByte(line, ':'); i > 0 {
				host, port = line[1:i], line[i+1:]
			}
			num, e := strconv.Atoi(port)
			if found && e == nil && num > 0 && num <= 65535 {
				out = append(out, listener{num, bindScope(host), name})
			}
		}
	}
	return out
}
func localInventory(ctx context.Context) inventory {
	out := inventory{Listeners: []listener{}}
	if runtime.GOOS == "darwin" {
		s := command(ctx, "/usr/sbin/lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn")
		out.Listeners = macListeners(s)
		if s == "" {
			raw := command(ctx, "/usr/sbin/netstat", "-an", "-p", "tcp")
			if raw == "" {
				out.ListenerIssue = "No visible TCP listeners · check OS access"
			}
			for _, line := range strings.Split(raw, "\n") {
				f := strings.Fields(line)
				if len(f) < 6 || f[5] != "LISTEN" {
					continue
				}
				if i := strings.LastIndexByte(f[3], '.'); i > 0 {
					num, e := strconv.Atoi(f[3][i+1:])
					if e == nil {
						out.Listeners = append(out.Listeners, listener{num, bindScope(f[3][:i]), ""})
					}
				}
			}
		}
	} else {
		available := false
		for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			b, e := os.ReadFile(file)
			if e != nil {
				continue
			}
			available = true
			for _, line := range strings.Split(string(b), "\n") {
				f := strings.Fields(line)
				if len(f) < 4 || f[3] != "0A" {
					continue
				}
				addr, port, _ := strings.Cut(f[1], ":")
				n, e := strconv.ParseUint(port, 16, 16)
				if e != nil {
					continue
				}
				scope := "bound"
				switch addr {
				case "00000000", "0100007F":
					scope = "v4"
				case strings.Repeat("0", 32), strings.Repeat("0", 24) + "01000000":
					scope = "v6"
				}
				out.Listeners = append(out.Listeners, listener{int(n), scope, ""})
			}
		}
		if !available {
			out.ListenerIssue = "No permission to read listener information"
		}
	}
	return out
}

var dbName = regexp.MustCompile(`(^|[._-])(postgres(ql)?|postmaster|timescaledb|mysqld?|mariadbd?)([._-]|$)`)
var webName = regexp.MustCompile(`(^|[._-])(https?|api|web|frontend|backend|nginx|caddy|apache2?|node|uvicorn|gunicorn|httpd|traefik|fastapi|flask|kestrel|tomcat)([._-]|$)`)

func protocol(owner string, port int) string {
	name := strings.ToLower(filepath.Base(owner))
	// A common port alone is poor evidence for these OS services.
	switch name {
	case "controlcenter", "controlce", "airplayxpchelper", "sshd", "ssh", "rapportd", "mdnsresponder", "redis-server":
		return ""
	}
	switch port {
	case 5432:
		return "postgres"
	case 3306:
		return "mysql"
	}
	if m := dbName.FindStringSubmatch(name); m != nil {
		if strings.HasPrefix(m[2], "m") {
			return "mysql"
		}
		return "postgres"
	}
	switch port {
	case 443, 8443, 9443, 10443, 4443:
		return "https"
	case 80, 81, 3000, 3001, 4000, 4200, 5000, 5001, 5173, 5678, 7000, 8000, 8001, 8008, 8080, 8081, 8088, 8090, 8888, 9000, 9090:
		return "http"
	}
	if port >= 1024 && webName.MatchString(name) {
		return "http"
	}
	return ""
}
func scopeRank(s string) int {
	if s == "v4" {
		return 0
	}
	if s == "v6" {
		return 1
	}
	return 2
}

func (n *node) suggestions() []candidate {
	if !n.profile.servicesEnabled() || n.fault != "" || n.demo {
		return nil
	}
	var out []candidate
	used := map[int]bool{}
	hasDB := map[string]bool{}
	for _, d := range n.profile.Checks.Databases {
		used[d.Port] = true
		hasDB[d.Engine] = true
	}
	for port, s := range n.started {
		used[port] = true
		hasDB[s.Engine] = true
	}
	add := func(name, engine string, port int, scope string) {
		if engine == "" || port < 0 || port > 65535 || len(out) >= 96 {
			return
		}
		if scope != "internal" && port > 0 {
			if used[port] {
				return
			}
			used[port] = true
		}
		if name == "" {
			name = "listener"
		}
		kind := "web"
		if engine == "postgres" || engine == "mysql" {
			kind = "db"
			hasDB[engine] = true
		}
		v := candidate{kind, engine, clean(name), port, scope}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, r := range n.readings("docker") {
		ctr := r.Container
		if ctr == nil || !ctr.Running {
			continue
		}
		name := strings.TrimPrefix(r.Name, "docker/")
		hint := protocol(name, 0)
		if hint == "" {
			hint = protocol(ctr.Service, 0)
		}
		if len(ctr.Ports) == 0 && hint != "" {
			add(name, hint, 0, "internal")
		}
		ports := slices.Clone(ctr.Ports)
		slices.SortStableFunc(ports, func(a, b model.Port) int { return scopeRank(a.IP) - scopeRank(b.IP) })
		for _, p := range ports {
			if p.Type != "tcp" {
				continue
			}
			engine := protocol(name, p.PrivatePort)
			if engine == "" {
				engine = protocol(ctr.Service, p.PrivatePort)
			}
			if engine == "" {
				engine = protocol(name, p.PublicPort)
			}
			if p.PublicPort > 0 {
				add(name, engine, p.PublicPort, p.IP)
			} else {
				add(name, engine, p.PrivatePort, "internal")
			}
		}
	}
	listeners := slices.Clone(n.inventory.Listeners)
	slices.SortStableFunc(listeners, func(a, b listener) int { return scopeRank(a.Bind) - scopeRank(b.Bind) })
	for _, l := range listeners {
		if l.Port < 1 || (l.Bind != "v4" && l.Bind != "v6" && l.Bind != "bound") {
			continue
		}
		add(l.Owner, protocol(l.Owner, l.Port), l.Port, l.Bind)
	}
	for _, proc := range n.extra.Processes {
		engine := protocol(proc.Name, 0)
		if engine != "" && !hasDB[engine] {
			add(proc.Name, engine, 0, "process")
		}
	}
	for _, svc := range n.extra.Services {
		if svc.State != "active" {
			continue
		}
		engine := protocol(svc.Name, 0)
		if engine != "" && !hasDB[engine] {
			add(svc.Name, engine, 0, "process")
		}
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		order := func(c candidate) int {
			if c.Port == 0 || c.Bind == "internal" || c.Bind == "bound" {
				return 1
			}
			return 0
		}
		if x := order(a) - order(b); x != 0 {
			return x
		}
		return a.Port - b.Port
	})
	return out
}
func (n *node) suggested(kind string) []candidate {
	return slices.DeleteFunc(n.suggestions(), func(s candidate) bool { return s.Kind != kind })
}
func (n *node) inventoryMessage() string {
	if n.fault != "" {
		return "SSH unavailable"
	}
	if n.inventory.ListenerIssue != "" {
		return clean(n.inventory.ListenerIssue)
	}
	return "No matching services found"
}
