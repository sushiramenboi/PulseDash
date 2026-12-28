package dashboard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

func TestServerBookAndShortcuts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if e := os.Mkdir(filepath.Join(dir, ".ssh"), 0700); e != nil {
		t.Fatal(e)
	}
	original := []byte("Host build-01 qa-node\n  User user\nHost * !forbidden\nHost=qa-node\nHost *.example\n")
	path := filepath.Join(dir, ".ssh", "config")
	if e := os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	b, e := loadBook()
	if e != nil {
		t.Fatal(e)
	}
	if got := b.profiles(); len(got) != 2 || got[0].SSH != "build-01" {
		t.Fatal(got)
	}
	o, e := parse(nil)
	if e != nil || !o.picker {
		t.Fatal(o, e)
	}
	if _, e := os.Stat(b.file); !os.IsNotExist(e) {
		t.Fatal("listing created settings")
	}
	l := login{Name: "West", SSH: "ops@host.example", Port: 2022, Auth: "password", DockerEngine: "user", Discovery: "auto"}
	if e := b.change("", &l); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"west"}, {"connect", "West"}, {"build-01"}} {
		o, e := parse(args)
		if e != nil || o.picker || len(o.hosts) != 1 || o.hosts[0].SSH == "" {
			t.Fatal(o, e)
		}
	}
	l.Port = 2222
	if e := b.change("West", &l); e != nil {
		t.Fatal(e)
	}
	saved, e := loadBook()
	if e != nil || len(saved.Saved) != 1 || saved.Saved[0] != l {
		t.Fatal(e)
	}
	st, e := os.Stat(b.file)
	if e != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal("profile permissions")
	}
	if e := b.change("West", nil); e != nil {
		t.Fatal(e)
	}
	if e := saved.change("West", &l); e == nil {
		t.Fatal("overwrote concurrent edit")
	}
	if data, e := os.ReadFile(path); e != nil || string(data) != string(original) {
		t.Fatal("changed ssh configuration")
	}
}

func TestConnectionValidation(t *testing.T) {
	for _, p := range []Profile{
		{Name: "test", SSH: "host", Port: 65536}, {Name: "test", SSH: "host", Port: -1},
		{Name: "test", SSH: "host", Auth: "password", IdentityFile: "~/id"},
		{Name: "test", SSH: "host", IdentityFile: "-Ffile"}, {Name: "test", SSH: "-ostuff"},
		{Name: "bad", SSH: "user@host\nnext"}, {Name: "test", SSH: "host", Discovery: "SCAN"},
		{Name: "test", SSH: "host", DockerEngine: "tcp://other"},
	} {
		if p.validate("/") == nil {
			t.Fatalf("accepted bad settings %+v", p)
		}
	}
	p := Profile{Name: "v6", SSH: "dev@2001:db8::1", Port: 2222, Auth: "key", IdentityFile: "~/test id"}
	if e := p.validate("/"); e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{"-oPort=2222", "-oStrictHostKeyChecking=ask", "-oPreferredAuthentications=publickey", "-oForwardAgent=no", "-oClearAllForwardings=yes"} {
		if !slices.Contains(connectionArgs(p, true), v) {
			t.Fatal(v)
		}
	}
	if strings.Contains(script(p, "sample", ".", action{}, false), "test id") {
		t.Fatal("leaked client path")
	}
}
func TestPickerSizesAndOptions(t *testing.T) {
	m := picker{book: &serverBook{Saved: []login{{Name: "server-a", SSH: "node-a"}}}}
	m.refresh("server-a")
	if m.index != 1 {
		t.Fatal(m.index)
	}
	for _, color := range []paint{false, true} {
		m.color = color
		for _, form := range []*loginForm{nil, newForm(login{}, false)} {
			m.form = form
			if form != nil {
				form.field = 12
			}
			for _, dims := range [][2]int{{10, 5}, {56, 14}, {80, 24}, {120, 36}} {
				rows := m.render(dims[0], dims[1])
				if len(rows) > dims[1] {
					t.Fatal("height")
				}
				for _, s := range rows {
					if width(s) >= dims[0] || (!bool(color) && strings.ContainsRune(s, 27)) {
						t.Fatalf("overflow: %v %q", dims, s)
					}
				}
			}
		}
	}
	f := newForm(login{}, false)
	f.fields[1] = "dev@node-a"
	f.fields[6] = "off"
	l, err := f.value()
	if err != nil || l.Name != "node-a" || l.profile().dockerEnabled() || !l.profile().servicesEnabled() {
		t.Fatal(l, err)
	}
}

func TestDiscoveryModes(t *testing.T) {
	o, e := parse([]string{"--ssh", "Box=user@box"})
	if e != nil || !o.hosts[1].dockerEnabled() || !o.hosts[1].servicesEnabled() {
		t.Fatal(o, e)
	}
	o, e = parse([]string{"--no-discovery", "--ssh", "Box=user@box"})
	if e != nil || o.hosts[1].dockerEnabled() || o.hosts[1].servicesEnabled() {
		t.Fatal(o, e)
	}
	path := filepath.Join(t.TempDir(), "fleet.json")
	if e := os.WriteFile(path, []byte(`{"hosts":[{"name":"a","ssh":"alpha","checks":{"docker":false}},{"name":"b","ssh":"beta"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	o, e = parse([]string{"--fleet", path})
	if e != nil || o.hosts[0].dockerEnabled() || !o.hosts[1].dockerEnabled() {
		t.Fatal("explicit opt out ignored")
	}
}
func TestDiscoveryFromHostEvidence(t *testing.T) {
	n := newNode(Profile{Name: "box", SSH: "generic-host"}, false)
	listeners := []listener{{9443, "v6", "nginx"}, {9443, "v4", "nginx"}, {5432, "v4", "postgres"}, {8888, "v4", "docker-proxy"}, {22, "v4", "sshd"}, {5000, "v4", "ControlCenter"}, {19888, "v4", "mysqld"}}
	n.remoteData(remoteSample{
		Host: &model.Host{MemoryTotal: 100}, Listeners: &listeners, DockerChecked: true, DockerEngine: "rootless",
		Containers: []container{
			{ID: "123456789abc", Name: "gateway", State: "running", Ports: []model.Port{{PrivatePort: 80, PublicPort: 8888, IP: "0.0.0.0", Type: "tcp"}, {PrivatePort: 80, PublicPort: 8888, IP: "::", Type: "tcp"}}},
			{ID: "123456789abd", Name: "storage", State: "running", Ports: []model.Port{{PrivatePort: 5432, PublicPort: 15432, IP: "127.0.0.1", Type: "tcp"}}},
			{ID: "123456789abe", Name: "other", State: "running", Service: "mariadb"},
			{ID: "123456789abf", Name: "old", State: "exited", Ports: []model.Port{{PrivatePort: 443, PublicPort: 4443, Type: "tcp"}}},
		},
	}, sampleTime)
	n.tick(sampleTime)
	web, db := n.suggested("web"), n.suggested("db")
	if len(web) != 2 || web[0].Name != "gateway" || web[1].Engine != "https" || web[1].Bind != "v4" {
		t.Fatal(web)
	}
	if len(db) != 4 || db[1].Port != 15432 || db[2].Engine != "mysql" || db[3].Bind != "internal" {
		t.Fatal(db)
	}
	if len(n.readings("db")) != 0 || len(n.readings("web")) != 0 {
		t.Fatal("suggestion treated as a measurement")
	}
	if n.alerts() != 1 {
		t.Fatal("expected only exited container")
	}
	r, _ := n.tl.Latest().Find("docker/gateway")
	if r.Container.PortSummary() != "8888→80" || r.Container.Engine != "rootless" {
		t.Fatal(r.Container)
	}
	n.profile.Checks.Databases = []config.Database{{Name: "pg", Engine: "postgres", Port: 15432}}
	if len(n.suggested("db")) != 3 {
		t.Fatal("duplicate configured database")
	}
	n.apply(update{fault: "offline"}, sampleTime.Add(time.Second))
	if len(n.suggestions()) != 0 {
		t.Fatal("stale suggestions")
	}
}
func TestCheckConfirmation(t *testing.T) {
	o, err := parse([]string{"local"})
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(o, sampleTime)
	n := a.current()
	n.inventory.Listeners = macListeners("p123\ncnginx\nn*:8181\np9\ncpostgres\nn[::1]:15432\n")
	if len(n.suggested("db")) != 1 || n.suggested("db")[0].Bind != "v6" {
		t.Fatal(n.suggestions())
	}
	press(t, a, "5", "\r", "\r")
	if a.check == nil || len(n.started) != 0 {
		t.Fatal("request sent before confirmation")
	}
	a.render(80, 24)
	press(t, a, "h", "i", "\t")
	if a.check.item.Engine != "https" || a.check.path != "/hi" {
		t.Fatal(a.check)
	}
	press(t, a, "esc")
	if a.check != nil || len(n.started) != 0 {
		t.Fatal("cancel failed")
	}
	for _, path := range []string{"//bad", "http://x", "/path?token=bad", "/\r", "/a b", "/bad#fragment", "/invalid%"} {
		if validPath(path) {
			t.Fatal(path)
		}
	}
	if !validPath("/api/status") {
		t.Fatal("normal path rejected")
	}
	a.configure(candidate{Kind: "db", Engine: "mysql", Port: 3306, Bind: "internal"})
	if a.check != nil {
		t.Fatal("enabled unpublished port")
	}
	press(t, a, "6", "\r")
	a.render(80, 24)
	n.inventory.Listeners = nil
	press(t, a, "\r")
	if a.check != nil || len(n.started) > 0 {
		t.Fatal("stale selection accepted")
	}
	if a.key(context.Background(), "s", nil) != selectHost {
		t.Fatal("switch server")
	}
}
func TestSentinelMessages(t *testing.T) {
	n := newNode(Profile{Name: "a", SSH: "remote"}, false)
	v := remoteSample{Host: &model.Host{MemoryTotal: 100}, DockerChecked: true, DockerError: "Docker access denied · check socket permissions"}
	n.remoteData(v, sampleTime)
	n.tick(sampleTime)
	if !strings.Contains(paint(false).docker(n, 72, 8)[0], "access denied") {
		t.Fatal(n.tl.Latest())
	}
	v.Containers = []container{}
	n.remoteData(v, sampleTime.Add(time.Second))
	n.tick(sampleTime.Add(time.Second))
	if !strings.Contains(paint(false).docker(n, 72, 8)[0], "No containers") {
		t.Fatal(n.tl.Latest())
	}
	s, _ := json.Marshal(n.suggestions())
	if strings.Contains(string(s), "password") {
		t.Fatal("profile leaked")
	}
}
