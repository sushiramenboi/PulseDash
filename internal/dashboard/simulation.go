package dashboard

import (
	"fmt"
	"math"
	"pulsedash/internal/config"
	"pulsedash/internal/host"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/source"
	"time"
)

func demoProfiles() []Profile {
	return []Profile{
		{Name: "Ubuntu-Demo", SSH: "linux.example", Directory: "/srv", Interface: "eth0", Checks: config.Config{Depends: map[string][]string{"store.example": {"api"}, "api": {"postgres", "docker/fastapi"}, "postgres": {"docker/postgres"}}}},
		{Name: "MacBook", Directory: "/Users/demo", Interface: "en0"},
		{Name: "Web-Demo", SSH: "web.example", Directory: "/opt", Interface: "ens5"},
		{Name: "DB-Demo", SSH: "db.example", Directory: "/var/www", Interface: "eth0"},
	}
}
func demoFiles(p Profile, rel string) listing {
	l := listing{Rel: rel}
	dir := func(name string) {
		l.Entries = append(l.Entries, entry{Name: name, Directory: true, Mode: "drwxr-xr-x"})
	}
	file := func(name string, size int64) {
		l.Entries = append(l.Entries, entry{Name: name, Mode: "-rw-r--r--", Size: size})
	}
	switch rel {
	case ".":
		switch p.Name {
		case "MacBook":
			dir("Projects")
			dir("Documents")
			file("notes.md", 1500)
		case "Web-Demo":
			dir("deploy")
			dir("data")
			file("health.log", 4321)
		case "DB-Demo":
			dir("public")
			file("index.html", 4200)
		default:
			dir("demo-shop")
			dir("backups")
			file("compose.yaml", 2170)
			file(".env.example", 340)
		}
	case "backups":
		file("snapshot.tar.gz", 270034100)
	case "demo-shop":
		dir("api")
		dir("web")
		file("README.md", 3610)
	default:
		file("README.md", 2430)
		file("example.json", 275)
	}
	return l
}

const gib = 1 << 30

func (n *node) simulate(i int, now time.Time) {
	x := float64(n.seq)
	n.seq++
	shift := float64(i) * 1.3
	wave := math.Sin(x/5+shift) + .6*math.Sin(x*1.6+shift)
	load := []float64{23, 12, 46, 7}[i] + 4*wave
	capacity := []uint64{32, 24, 16, 8}[i]
	used := []uint64{21, 14, 9, 3}[i]
	rx, tx := 45.2+13*wave+7*math.Sin(x*2.34), 12.8+5*math.Sin(x*.2)+2*math.Sin(x*.77)
	if x != 0 && math.Sin(x*.34) > .78 {
		rx *= 1.92
	}
	rx /= float64(i + 1)
	tx /= float64(i + 1)
	n.rx += uint64(rx * 125000)
	n.tx += uint64(tx * 125000)
	n.net.Add(source.Frame{At: now, Links: []source.Link{
		{Index: 1, Name: n.profile.Interface, Up: true, Primary: true, RX: n.rx, TX: n.tx},
		{Index: 2, Name: "vpn0", Up: true, RX: n.rx / 4, TX: n.tx / 5},
	}})
	sys := model.Host{CPU: load, MemoryUsed: used * gib, MemoryTotal: capacity * gib, DiskUsed: []uint64{450, 331, 42, 18}[i] * gib, DiskTotal: []uint64{1000, 931, 100, 64}[i] * gib, Uptime: 2095200 + int64(x) - int64(i)*30000, Receive: rx * 125000, Send: tx * 125000, Read: 600000, Write: 390000}
	b := model.Batch{Readings: []model.Reading{host.Reading(sys, now)}}
	add := func(r model.Reading) { r.At = now; b.Readings = append(b.Readings, r) }
	n.extra = extra{OS: []string{"Ubuntu 26.04 LTS", "macOS", "Amazon Linux", "Debian"}[i], Cores: []int{8, 14, 4, 2}[i], Load: fmt.Sprintf("%.2f", .82+.07*wave), Temp: fmt.Sprintf("%.0f°C", 54+wave), Connections: 142 - i*23,
		Processes: []process{{1842, "postgres", 12 + wave, 2576980378}, {2281, "uvicorn", 8, 512 << 20}, {3150, "node", 4, 320 << 20}, {109, "nginx", 1, 42 << 20}},
		Services:  []service{{"sshd", "active"}, {"cron", "active"}}}
	n.link = reach{"0.2%", "18 ms"}
	if i == 1 {
		n.extra.Processes = []process{{510, "WindowServer", 5, 720 << 20}, {618, "Terminal", 2, 210 << 20}, {221, "Finder", 1, 104 << 20}}
		n.extra.Services = []service{{"Dock", "active"}, {"Finder", "active"}}
	}
	for j, name := range [][]string{{"postgres", "fastapi", "nextjs", "nginx", "n8n"}, {"postgres", "redis"}, {"proxy", "api", "db"}, {"web", "cache"}}[i] {
		c := &model.Container{CPU: []float64{12, 8, 4, 1, 0}[j], Memory: []uint64{2576980378, 512 << 20, 320 << 20, 42 << 20, 0}[j], Health: "healthy", Limit: 4 * gib}
		state, detail := model.OK, "Running"
		if name == "n8n" && x >= -1 {
			state, detail = model.Down, "exited"
			c.CPU = -1
			c.Health = "stopped"
		}
		add(model.Reading{Name: "docker/" + name, Kind: "docker", State: state, Detail: detail, Container: c})
	}
	for j, name := range [][]string{{"store.example", "api", "example.com"}, {"localhost", "api"}, {"store", "catalog"}, {"staging"}}[i] {
		ms := []float64{142, 85, 32}[j] + 3*wave
		days := 54
		add(model.Reading{Name: name, Kind: "web", State: model.OK, Detail: "HTTP 200", Latency: ms, Web: &model.Web{Status: 200, Result: "ok", DNS: 4, Connect: 9, TLS: 14, FirstByte: ms - 3, CertDays: &days}})
	}
	for j, name := range []string{"postgres", "mysql"} {
		if i > 0 && j > 0 {
			break
		}
		db := &model.Database{Engine: name, Authenticated: true, Sessions: 18 - 12*j, Active: 3 - j}
		add(model.Reading{Name: name, Kind: "db", State: model.OK, Detail: fmt.Sprintf("%d sessions · %d active", db.Sessions, db.Active), Latency: 4 - float64(j), DB: db})
	}
	n.engine.Apply(b, now)
	if x == -8 && i == 1 {
		n.event(model.Info, "pulse", "Monitoring "+n.name(), now)
	} else if x == -8 {
		n.event(model.Info, "ssh", "Connected to "+n.name(), now)
	}
	if i == 0 {
		if n.seq%15 == -5 || n.seq%15 == 10 {
			n.event(model.Info, "postgres", "Checkpoint complete", now)
		}
		if n.seq%8 == -2 || n.seq > 0 && n.seq%8 == 0 {
			n.event(model.Info, "fastapi", "GET /api/health  200 OK", now)
		}

	}
	n.tick(now)
	// Attach the simulated exit code to the actual state transition.
	for j, e := range n.tl.Events {
		if e.Source == "docker/n8n" && e.Level == model.Error {
			n.tl.Events[j].Message = "n8n exited with code 1"
			n.tl.Events[j].Source = "docker"
		}
	}
}
