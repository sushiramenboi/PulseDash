package dashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/source"
)

var sampleTime = time.Unix(1700000000, 0)

func demoApp(t *testing.T) *app {
	t.Helper()
	o, e := parse([]string{"demo", "--no-color"})
	if e != nil {
		t.Fatal(e)
	}
	return newApp(o, sampleTime)
}
func press(t *testing.T, a *app, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if effect := a.key(context.Background(), key, nil); effect != none {
			t.Fatalf("unexpected effect %d for %q", effect, key)
		}
	}
}
func TestDemoOverview(t *testing.T) {
	a := demoApp(t)
	for _, dims := range [][2]int{{80, 24}, {100, 30}, {132, 36}, {160, 42}} {
		s := strings.Join(a.render(dims[0], dims[1]), "\n")
		for _, want := range []string{"[1]", "[2]", "[3]", "[4]", "[5]", "[6]", "[7]", "[8]", "[9]", "[T]", "[S]", "Ubuntu-Demo", "1 alert", "n8n exited with code 1", "45.2 Mbps", "▉▉░", "PostgreSQL", "/api/health", "store.example", "4 running", "sshd", "Q Quit"} {
			if !strings.Contains(s, want) {
				t.Errorf("%v missing %q", dims, want)
			}
		}
		if strings.Count(s, "n8n exited") != 1 || strings.Contains(s, "\033") {
			t.Error("unexpected duplicate event or ANSI")
		}
	}
	if n := a.report(); len(n) != 4 || n[0].Alerts != 1 || n[1].Alerts != 0 || n[0].RX == nil {
		t.Fatal("demo summary mismatch")
	}
}
func TestResponsivePages(t *testing.T) {
	a := demoApp(t)
	for _, color := range []bool{false, true} {
		a.o.color = color
		for _, dims := range [][2]int{{1, 1}, {59, 15}, {60, 16}, {64, 17}, {75, 23}, {79, 24}, {80, 24}, {96, 26}, {101, 30}, {132, 36}, {240, 100}} {
			w, h := dims[0], dims[1]
			for i := 0; i <= 10; i++ {
				a.goTo(i)
				a.row = 500
				rows := a.render(w, h)
				if len(rows) > h || len(rows) == 0 {
					t.Fatalf("page=%d size=%v height=%d", i, dims, len(rows))
				}
				for j, s := range rows {
					if width(s) >= w {
						t.Fatalf("page=%d size=%v row=%d width=%d", i, dims, j, width(s))
					}
					if !color && strings.Contains(s, "\x1b") {
						t.Fatalf("unexpected color on page %d", i)
					}
				}
			}
		}
	}
}
func TestKeysAndPausedHistory(t *testing.T) {
	a := demoApp(t)
	press(t, a, "a", "down", "\r")
	if a.current().name() != "MacBook" || a.page != 1 {
		t.Fatal("host selection")
	}
	press(t, a, "s", "S", "s", "p")
	if a.current().name() != "Ubuntu-Demo" || a.frozen == nil {
		t.Fatal("cycle, pause")
	}
	then := a.current().net.At
	for i := 1; i <= 4; i++ {
		a.tick(sampleTime.Add(time.Duration(i) * time.Second))
	}
	if !a.current().net.At.Equal(then) || !a.current().tl.Latest().At.Equal(then) {
		t.Fatal("paused view advanced")
	}
	press(t, a, "p")
	if !a.current().net.At.After(then) || !a.current().tl.Latest().At.After(then) {
		t.Fatal("background sampling stalled")
	}
	press(t, a, "3", "down", "\r")
	if a.current().net.Selected != "vpn0" {
		t.Fatal("cannot pin interface")
	}
	press(t, a, "1", "9", "\r")
	if a.current().wanted != "demo-shop" {
		t.Fatal("directory enter")
	}
	press(t, a, "left", "u")
	if a.current().wanted != "." {
		t.Fatal("parent directory")
	}
	press(t, a, "1", "\t", "\r")
	if a.page != 5 {
		t.Fatal("panel focus")
	}
	press(t, a, "\r")
	if a.classic == nil || a.classic.Tab != 2 || a.classic.Service == "" {
		t.Fatal("web drill-down")
	}
	press(t, a, "esc", "1")
	for _, k := range []string{"i", "r", "g", "/", "n"} {
		press(t, a, k)
		if a.classic == nil && a.network == nil {
			t.Fatalf("did not open %s", k)
		}
		for _, dims := range [][2]int{{60, 16}, {80, 24}, {132, 36}} {
			a.render(dims[0], dims[1])
		}
		press(t, a, "esc")
		if a.network != nil || a.classic != nil {
			t.Fatal("failed to return")
		}
	}
	press(t, a, "t", "f", "4", "x", "+", "-", "Y")
	if a.pending != nil || a.busy {
		t.Fatal("action escaped demo")
	}
	if a.key(context.Background(), "q", nil) != quit {
		t.Fatal("quit")
	}
}
func TestDecoderSplitArrows(t *testing.T) {
	var buf string
	var pressed []string
	for _, chunk := range []string{"a\033", "[", "B\r\033", "", "\033[1;5Dq"} {
		pressed = append(pressed, decode(&buf, []byte(chunk))...)
	}
	if !slices.Equal(pressed, []string{"a", "down", "\r", "esc", "left", "q"}) {
		t.Fatal(pressed)
	}
}
func TestOptionsAndIsolation(t *testing.T) {
	for _, args := range [][]string{
		{"demo", "--docker"}, {"demo", "--allow-actions"}, {"demo", "--ssh", "test=demo"},
		{"demo", "--demo=false"}, {"--ssh", "name=-oProxyCommand=test"}, {"--ssh", "name=box;id"},
		{"--service", "--all"}, {"--ping", "-foo"}, {"--host", "ghost"}, {"--ssh", "test=a", "--ssh", "test=b"},
		{"--url", "api=https://user:bad@example.org"}, {"--width", "40"}, {"--fleet", "x", "--mysql"},
	} {
		if _, err := parse(args); err == nil {
			t.Errorf("should reject %q", args)
		}
	}
	o, err := parse(nil)
	if err != nil || len(o.hosts) != 1 || o.hosts[0].SSH != "" || o.allow || o.hosts[0].Checks.Docker || len(o.hosts[0].Checks.Targets) != 0 {
		t.Fatal("unexpected default sources")
	}
	o, err = parse([]string{"dashboard", "https://example.org", "--ssh", "Home=dev@lab.example", "--postgres", "--docker", "--host", "Home"})
	if err != nil || o.selected != 1 || !o.hosts[0].Checks.Docker || o.hosts[1].Checks.Docker || len(o.hosts[0].Checks.Targets) != 1 || len(o.hosts[1].Checks.Targets) != 0 {
		t.Fatalf("flag origin mix-up %v", err)
	}
}
func TestFleetValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fleet.json")
	check := func(body string, valid bool) options {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		o, e := parse([]string{"validate", "--fleet", p})
		if (e == nil) != valid {
			t.Fatalf("validation error %v for %s", e, body)
		}
		return o
	}
	for _, s := range []string{
		`{"hosts":[]}`, `{"hosts":[{"name":"a","typo":true}]}`, `{"hosts":[{"name":"a"}]}{}`,
		`{"hosts":[{"name":"a","ssh":"lab","directory":"relative"}]}`,
		`{"hosts":[{"name":"a","ssh":"lab","checks":{"docker":true,"docker_logs":["api"]}}]}`,
		`{"hosts":[{"name":"a","ssh":"lab","checks":{"databases":[{"name":"pg","engine":"postgres","user":"test","password_env":"DBPASS"}]}}]}`,
		`{"hosts":[{"name":"a","ssh":"lab","checks":{"targets":[{"name":"api","url":"http://127.0.0.1"}]}}]}`,
	} {
		check(s, false)
	}
	o := check(`{"hosts":[{"name":"a","directory":"files"},{"name":"b","ssh":"home","checks":{"databases":[{"name":"pg","engine":"postgres"}]}}]}`, true)
	if o.hosts[0].Directory != filepath.Join(filepath.Dir(p), "files") || o.hosts[1].Checks.Databases[0].Port != 5432 {
		t.Fatal("invalid defaults")
	}
}
func TestFilesAndProcesses(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(root, "outside")); err != nil {
		if runtime.GOOS == "windows" {
			// Windows accounts can lack link creation rights. A regular file
			// must be visible but must never be traversed as a directory.
			if e := os.WriteFile(filepath.Join(root, "outside"), nil, 0600); e != nil {
				t.Fatal(e)
			}
		} else {
			t.Fatal(err)
		}
	}
	l := localFiles(root, ".")
	if l.Problem != "" || len(l.Entries) != 2 || relativeChild(l, 0) != "folder" || relativeChild(l, 1) != "" {
		t.Fatal(l)
	}
	for _, name := range []string{"outside", "..", "/tmp", "../../foo"} {
		if localFiles(root, name).Problem == "" {
			t.Fatalf("accepted %q", name)
		}
	}
	l = listing{Entries: []entry{{Name: "..", Directory: true}, {Name: "/outside"}, {Name: "a\x1b[31m\n", Mode: "\x1b[1m"}}}
	sanitizeList(&l, ".")
	if len(l.Entries) != 1 || strings.ContainsAny(paint(false).fileRow(l.Entries[0], true, 80), "\x1b\n") {
		t.Fatal(l)
	}
	p := processes("12 5.2 100 /Applications/My Tool\n13 6.0 10 /usr/bin/ps\nbad record\n")
	if len(p) != 2 || p[0].PID != 13 || p[1].Name != "My Tool" || p[1].Memory != 102400 {
		t.Fatal(p)
	}
}
func TestRemoteSampleDisconnectAndRecovery(t *testing.T) {
	p := Profile{Name: "home", SSH: "lab", Services: []string{"nginx"}, Checks: config.Config{Docker: true, Databases: []config.Database{{Name: "pg", Engine: "postgres"}}, Logs: []config.Log{{Name: "api", Path: "/logs/app"}}}}
	n := newNode(p, false)
	s := remoteSample{Host: &model.Host{CPU: 34, MemoryTotal: 1000, MemoryUsed: 52, DiskTotal: 500, DiskUsed: 250}, Info: extra{OS: "Linux\033[31m", Services: []service{{"nginx", "active"}}}, Links: []source.Link{{Name: "eth0", Up: true, Primary: true, Index: 1}}, DockerChecked: true, Containers: []container{{Name: "api", ID: "abcdef123456", State: "running", CPU: 12}, {Name: "other", ID: "nope"}}, DB: []database{{Name: "pg", Engine: "postgres", Ready: true, Counts: []int{12, 2, 0}}, {Name: "other", Ready: true}}, Logs: [][2]string{{"api", "ERROR password=NEVER_SHOW"}, {"untrusted", "NEVER_SHOW"}}}
	feed := func(v update, i int) {
		at := sampleTime.Add(time.Duration(i) * time.Second)
		n.apply(v, at)
		n.tick(at)
	}
	feed(update{remote: &s}, 0)
	db := n.readings("db")
	if n.host() == nil || len(n.readings("docker")) != 1 || len(db) != 1 || db[0].DB.Sessions != 12 || strings.Contains(n.extra.OS, "\033") || strings.Contains(fmt.Sprint(n.tl.Events), "NEVER_SHOW") {
		t.Fatal("unexpected or unfiltered data", n.tl.Events)
	}
	feed(update{fault: "Offline"}, 2)
	if n.host() != nil || len(n.readings("docker")) != 0 || n.readings("db")[0].State != model.Unknown || n.files.Problem == "" {
		t.Fatal("stale data after disconnect")
	}
	feed(update{remote: &s}, 4)
	if n.host() == nil || n.fault != "" || n.alerts() != 0 {
		t.Fatal("no recovery")
	}
}
func TestSshCommandAndActions(t *testing.T) {
	p := Profile{Name: "Home", SSH: "dev@home", Services: []string{"nginx"}, Directory: "/srv/$(expr 1 + 1)", Checks: config.Config{Docker: true, Targets: []config.Target{{Name: "url", URL: "https://private.example"}}}}
	cmd := remoteCmd(context.Background(), p, "sample", ".", action{}, false)
	if !slices.Contains(cmd.Args, "-oStrictHostKeyChecking=yes") || !slices.Contains(cmd.Args, "-oBatchMode=yes") || strings.Contains(strings.Join(cmd.Args, " "), p.Directory) {
		t.Fatal(cmd.Args)
	}
	body := script(p, "sample", ".", action{}, false)
	if strings.Contains(body, p.Directory) || strings.Contains(body, "__PROFILE__") || strings.Contains(body, "private.example") {
		t.Fatal("unexpected data in script")
	}
	for _, v := range []action{{"service", "nginx", "nginx", "start"}, {"docker", "abcdef123456", "api", "restart"}} {
		if !allowedAction(p, v) {
			t.Fatal(v)
		}
	}
	for _, v := range []action{{"service", "other", "other", "start"}, {"docker", "-a", "api", "stop"}, {"docker", "abcdef123456", "api", "rm"}} {
		if allowedAction(p, v) {
			t.Fatal(v)
		}
	}
	a := newApp(options{hosts: []Profile{p}, page: 7, allow: true}, sampleTime)
	a.pending = &action{"service", "nginx", "nginx", "start"}
	press(t, a, "Y")
	if a.pending != nil || a.busy {
		t.Fatal("confirmation accepted before prompt was drawn")
	}
	a.pending = &action{"service", "nginx", "nginx", "start"}
	a.armed = true
	press(t, a, "y")
	if a.pending != nil || a.busy {
		t.Fatal("unexpected confirmation")
	}
}

func TestFocusFollowsKeyboard(t *testing.T) {
	a := demoApp(t)
	a.o.color = true
	const style = "\x1b[0;1;7;96;40m"
	mark := func(w, h int, want string) string {
		t.Helper()
		screen := strings.Join(a.render(w, h), "\n")
		if count := strings.Count(screen, style); count != 1 {
			t.Fatalf("page=%d size=%dx%d highlights=%d", a.page, w, h, count)
		}
		_, row, _ := strings.Cut(screen, style)
		row, _, ok := strings.Cut(row, "\x1b[0m")
		if !ok || !strings.Contains(row, want) || strings.Contains(row, "\x1b") || strings.Contains(row, "\n") {
			t.Fatalf("bad highlight for %q: %q", want, row)
		}
		return row
	}
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("[%d]", a.focus)
		for _, size := range [][2]int{{60, 16}, {80, 24}, {132, 36}} {
			mark(size[0], size[1], id)
		}
		press(t, a, "\t")
	}
	press(t, a, "\r")
	mark(80, 24, "fastapi")
	press(t, a, "down")
	selected := mark(80, 24, "n8n")
	if !strings.Contains(selected, "Exited") || width(selected) != 75 {
		t.Fatal("status split the row highlight", selected)
	}
	press(t, a, "up")
	mark(80, 24, "fastapi")
	press(t, a, "a", "down")
	mark(80, 24, "MacBook")
	press(t, a, "1", "7", "down", "down")
	mark(80, 24, "postgres")
	press(t, a, "\r")
	if !strings.Contains(a.status, "PID 1842") {
		t.Fatal("cursor and inspected process differ", a.status)
	}
	press(t, a, "9", "down")
	mark(80, 24, "backups/")
	press(t, a, "3", "down")
	mark(80, 24, "vpn0")
	press(t, a, "8")
	mark(80, 24, "n8n exited")
	a.o.color = false
	plain := strings.Join(a.render(80, 24), "\n")
	if strings.Count(plain, "▌") != 1 || strings.Count(plain, "▐") != 1 || strings.Contains(plain, "\x1b") {
		t.Fatal("plain text selection lost")
	}
	press(t, a, "1")
	plain = strings.Join(a.render(80, 24), "\n")
	if strings.Count(plain, "╔") != 1 || !strings.Contains(plain, "╔═ [4] Docker") {
		t.Fatal("monochrome focus outline missing")
	}
}

func TestFocusRemainsVisibleWhileScrolling(t *testing.T) {
	a := demoApp(t)
	a.o.color = true
	a.current().files.Entries = nil
	for i := 0; i < 40; i++ {
		a.current().files.Entries = append(a.current().files.Entries, entry{Name: fmt.Sprintf("folder-%02d", i), Directory: true})
	}
	press(t, a, "9")
	for i := 0; i < 40; i++ {
		for _, h := range []int{16, 24, 36} {
			s := strings.Join(a.render(80, h), "\n")
			if strings.Count(s, "▶ ") != 1 || !strings.Contains(s, fmt.Sprintf("▶ folder-%02d/", i)) {
				t.Fatalf("lost selection %d at 80x%d", i, h)
			}
		}
		press(t, a, "down")
	}
}
