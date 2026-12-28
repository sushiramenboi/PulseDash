package dashboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type process struct {
	PID    int
	Name   string
	CPU    float64
	Memory uint64
}
type service struct{ Name, State string }
type extra struct {
	OS          string
	Cores       int
	Load, Temp  string
	Connections int
	Processes   []process
	Services    []service
}
type reach struct{ Loss, RTT string }
type entry struct {
	Name            string
	Directory, Link bool
	Size            int64
	Mode            string
}
type listing struct {
	Rel     string
	Entries []entry
	Problem string
	More    bool
}

// Only application-generated styling may reach the terminal. Strip C0, C1,
// bidi overrides and other control codes from every external text field.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, s)
}

type limited struct {
	bytes.Buffer
	overflow bool
}

func (b *limited) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 2<<20 {
		b.overflow = true
		return 0, io.ErrShortBuffer
	}
	return b.Buffer.Write(p)
}
func output(cmd *exec.Cmd) ([]byte, error) {
	var b limited
	cmd.Stdout = &b
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if b.overflow {
		return nil, io.ErrShortBuffer
	}
	return b.Bytes(), nil
}
func command(parent context.Context, path string, args ...string) string {
	ctx, cancel := context.WithTimeout(parent, 1800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	data, err := output(cmd)
	if err != nil {
		return ""
	}
	return string(data)
}
func processes(s string) []process {
	var rows []process
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		pid, e := strconv.Atoi(f[0])
		cpu, e2 := strconv.ParseFloat(f[1], 64)
		kb, e3 := strconv.ParseUint(f[2], 10, 64)
		if e != nil || pid < 1 || e2 != nil || e3 != nil {
			continue
		}
		rows = append(rows, process{pid, clean(filepath.Base(strings.Join(f[3:], " "))), cpu, kb * 1024})
	}
	slices.SortStableFunc(rows, func(a, b process) int {
		if a.CPU > b.CPU {
			return -1
		}
		if a.CPU < b.CPU {
			return 1
		}
		return a.PID - b.PID
	})
	return rows[:min(len(rows), 64)]
}

func localServices(ctx context.Context, names []string) []service {
	var out []service
	active := map[string]string{}
	var raw string
	if runtime.GOOS == "darwin" {
		raw = command(ctx, "/bin/launchctl", "list")
		for _, l := range strings.Split(raw, "\n") {
			f := strings.Fields(l)
			if len(f) != 3 || f[0] == "PID" || !unit.MatchString(f[2]) {
				continue
			}
			state := "active"
			if f[0] == "-" {
				state = "idle"
			}
			active[f[2]] = state
		}
	} else {
		raw = command(ctx, "systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager")
		for _, l := range strings.Split(raw, "\n") {
			f := strings.Fields(l)
			if len(f) < 3 || !unit.MatchString(f[0]) {
				continue
			}
			active[strings.TrimSuffix(f[0], ".service")] = clean(f[2])
		}
	}
	if len(names) == 0 {
		for n, s := range active {
			if s == "active" {
				names = append(names, n)
			}
		}
		slices.Sort(names)
		names = names[:min(len(names), 12)]
	}
	for _, n := range names {
		key := n
		if runtime.GOOS == "linux" {
			key = strings.TrimSuffix(key, ".service")
		}
		state := active[key]
		if state == "" {
			state = "unknown"
		}
		out = append(out, service{n, state})
	}
	return out
}
func localExtra(ctx context.Context, p Profile) extra {
	x := extra{OS: "Linux", Cores: runtime.NumCPU(), Connections: -1}
	x.Processes = processes(command(ctx, "/bin/ps", "-axo", "pid=,pcpu=,rss=,comm="))
	x.Services = localServices(ctx, p.Services)
	if runtime.GOOS == "darwin" {
		x.OS = "macOS"
		if s := strings.Fields(command(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg")); len(s) >= 2 {
			x.Load = s[1]
		}
		if s := command(ctx, "/usr/sbin/netstat", "-an", "-p", "tcp"); s != "" {
			x.Connections = strings.Count(s, "ESTABLISHED")
		}
	} else {
		if b, err := os.ReadFile("/proc/loadavg"); err == nil {
			x.Load, _, _ = strings.Cut(string(b), " ")
		}
		for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			if b, err := os.ReadFile(f); err == nil {
				x.Connections = max(0, x.Connections)
				for _, l := range strings.Split(string(b), "\n") {
					if s := strings.Fields(l); len(s) > 3 && s[3] == "01" {
						x.Connections++
					}
				}
			}
		}
		if b, err := os.ReadFile("/sys/class/thermal/thermal_zone0/temp"); err == nil {
			if v, e := strconv.Atoi(strings.TrimSpace(string(b))); e == nil {
				x.Temp = fmt.Sprintf("%.0f°C", float64(v)/1000)
			}
		}
	}
	return x
}

var lossRE = regexp.MustCompile("([0-9.]+)% packet loss")
var rttRE = regexp.MustCompile("= [0-9.]+/([0-9.]+)/")

func localPing(ctx context.Context, target string) reach {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "ping", "-n", "-c", "3", target)
	c.Env = []string{"LC_ALL=C"}
	c.WaitDelay = time.Second
	b, _ := c.Output()
	var v reach
	if m := lossRE.FindSubmatch(b); m != nil {
		v.Loss = string(m[1]) + "%"
	}
	if m := rttRE.FindSubmatch(b); m != nil {
		v.RTT = string(m[1]) + " ms"
	}
	return v
}

// File browsing is metadata-only and rooted. Symlinks are shown, never followed.
func localFiles(root, rel string) listing {
	l := listing{Rel: rel, Problem: "Directory unavailable"}
	if !filepath.IsLocal(rel) {
		return l
	}
	d, err := os.OpenRoot(root)
	if err != nil {
		return l
	}
	defer d.Close()
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		if part == "." {
			continue
		}
		st, e := d.Lstat(part)
		if e != nil || !st.IsDir() {
			return l
		}
		child, e := d.OpenRoot(part)
		if e != nil {
			return l
		}
		defer child.Close()
		d = child
	}
	f, err := d.Open(".")
	if err != nil {
		return l
	}
	defer f.Close()
	rows, err := f.ReadDir(257)
	if err != nil && err != io.EOF {
		return l
	}
	l.Problem = ""
	l.More = len(rows) > 256
	for _, v := range rows[:min(256, len(rows))] {
		st, e := v.Info()
		if e != nil {
			continue
		}
		l.Entries = append(l.Entries, entry{v.Name(), st.IsDir(), st.Mode()&os.ModeSymlink != 0, st.Size(), st.Mode().String()})
	}
	orderFiles(&l)
	return l
}
func orderFiles(l *listing) {
	slices.SortFunc(l.Entries, func(a, b entry) int {
		if a.Directory != b.Directory {
			if a.Directory {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}
