package dashboard

import (
	"context"
	"fmt"
	"path/filepath"
	"pulsedash/internal/collect"
	"pulsedash/internal/engine"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
	"runtime"
	"strings"
	"time"
)

type node struct {
	profile   Profile
	inventory inventory
	started   map[int]candidate
	engine    *engine.Engine
	tl        model.Timeline
	net       *stream.Monitor
	extra     extra
	link      reach
	files     listing
	wanted    string
	fault     string
	last      time.Time
	demo      bool
	seq       int
	rx, tx    uint64
}

func newNode(p Profile, demo bool) *node {
	period := time.Second
	if p.SSH != "" && !demo {
		period = 2 * time.Second
	}
	return &node{profile: p, started: make(map[int]candidate), engine: engine.New(p.Checks.Depends), net: stream.New(period, p.Interface), wanted: ".", files: listing{Rel: ".", Problem: "Loading…"}, extra: extra{Connections: -1}, demo: demo}
}
func (n *node) event(level, src, msg string, now time.Time) {
	n.engine.Apply(model.Batch{Events: []model.Event{{Level: level, Message: msg, Source: src}}}, now)
}
func (n *node) tick(now time.Time) {
	n.engine.Tick(now)
	n.tl = n.engine.Snapshot()
}
func (n *node) readings(kind string) []model.Reading {
	var rows []model.Reading
	for _, r := range n.tl.Latest().Readings {
		if r.Kind == kind && (kind != "docker" || r.Name != "docker") {
			rows = append(rows, r)
		}
	}
	return rows
}
func (n *node) host() *model.Host {
	r, _ := n.tl.Latest().Find("host")
	if n.fault != "" {
		return nil
	}
	return r.Host
}
func (n *node) alerts() int {
	v := 0
	for _, r := range n.tl.Latest().Readings {
		if r.State == model.Slow || r.State == model.Down || r.Web != nil && r.Web.CertDays != nil && *r.Web.CertDays <= 14 {
			v++
		}
	}
	for _, s := range n.extra.Services {
		if s.State == "failed" {
			v++
		}
	}
	return v
}

type update struct {
	index     int
	inventory *inventory
	batch     *model.Batch
	network   *source.Frame
	info      *extra
	ping      *reach
	dir       *listing
	remote    *remoteSample
	fault     string
	done      bool
	result    string
}
type sender func(update) bool

func sendTo(ctx context.Context, index int, ch chan<- update) sender {
	return func(u update) bool {
		u.index = index
		select {
		case ch <- u:
			return true
		case <-ctx.Done():
			return false
		}
	}
}
func every(ctx context.Context, interval time.Duration, once bool, fn func() bool) {
	for ctx.Err() == nil {
		start := time.Now()
		if !fn() || once {
			return
		}
		delay := interval - time.Since(start)
		if delay < 0 {
			delay = interval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
func changes(ctx context.Context, s *collect.Session, send sender) {
	data, logs := s.Data, s.Logs
	for data != nil || logs != nil {
		var b model.Batch
		var ok bool
		select {
		case <-ctx.Done():
			return
		case b, ok = <-data:
			if !ok {
				data = nil
				continue
			}
		case b, ok = <-logs:
			if !ok {
				logs = nil
				continue
			}
		}
		b.Dropped += s.Lost()
		if !send(update{batch: &b}) {
			return
		}
	}
}
func startSources(ctx context.Context, h []Profile, once bool, ch chan<- update) int {
	count := 0
	for i, p := range h {
		send := sendTo(ctx, i, ch)
		launch := func(run func()) {
			count++
			go func() { defer send(update{done: true}); run() }()
		}
		if p.SSH != "" {
			launch(func() { remoteLoop(ctx, p, send, once) })
			if len(p.Checks.Targets) > 0 {
				launch(func() { changes(ctx, collect.StartWeb(ctx, p.Checks.Targets, once), send) })
			}
			continue
		}
		launch(func() {
			cfg := p.Checks
			cfg.Docker = p.dockerEnabled()
			changes(ctx, collect.StartDashboard(ctx, cfg, once, p.DockerEngine), send)
		})
		launch(func() {
			c := &source.Local{}
			defer c.Close()
			if once {
				first := c.Read(ctx)
				send(update{network: &first})
				select {
				case <-ctx.Done():
					return
				case <-time.After(300 * time.Millisecond):
				}
			}
			every(ctx, time.Second, once, func() bool { f := c.Read(ctx); return send(update{network: &f}) })
		})
		if runtime.GOOS == "windows" {
			launch(func() {
				every(ctx, 8*time.Second, once, func() bool {
					data := windowsLocal(ctx, p, "extra")
					u := update{info: &data.Info}
					if data.Listeners != nil {
						u.inventory = &inventory{*data.Listeners, data.ListenerIssue}
					}
					return send(u)
				})
			})
		} else {
			launch(func() {
				every(ctx, 3*time.Second, once, func() bool { x := localExtra(ctx, p); return send(update{info: &x}) })
			})
			if p.servicesEnabled() {
				launch(func() {
					every(ctx, 10*time.Second, once, func() bool { d := localInventory(ctx); return send(update{inventory: &d}) })
				})
			}
		}
		if p.Ping != "" {
			launch(func() {
				every(ctx, 20*time.Second, once, func() bool {
					if runtime.GOOS == "windows" {
						r := windowsLocal(ctx, p, "ping")
						return send(update{ping: r.Ping})
					}
					x := localPing(ctx, p.Ping)
					return send(update{ping: &x})
				})
			})
		}
		launch(func() { l := localFiles(p.Directory, "."); send(update{dir: &l}) })
	}
	return count
}
func (n *node) apply(u update, at time.Time) {
	if u.inventory != nil {
		n.inventory = *u.inventory
	}
	if u.batch != nil {
		n.engine.Apply(*u.batch, at)
	}
	if u.network != nil {
		n.net.Add(*u.network)
		if t := n.net.Current(); t != nil && t.Latest.Alert != "" {
			n.event(model.Warn, "network", t.Latest.Alert+" on "+t.Link.Name, at)
		}
	}
	if u.info != nil {
		for _, s := range u.info.Services {
			old := ""
			for _, v := range n.extra.Services {
				if v.Name == s.Name {
					old = v.State
					break
				}
			}
			if old != "" && old != s.State || old == "" && s.State == "failed" {
				level := model.Info
				if s.State != "active" {
					level = model.Warn
				}
				n.event(level, s.Name, "Service "+s.State, at)
			}
		}
		n.extra = *u.info
	}
	if u.dir != nil && u.dir.Rel == n.wanted {
		n.files = *u.dir
	}
	if u.ping != nil {
		n.link = *u.ping
	}
	if u.fault != "" {
		if n.fault != u.fault {
			n.event(model.Error, "ssh", u.fault, at)
		}
		n.fault = u.fault
		n.extra = extra{Connections: -1}
		n.inventory = inventory{}
		n.link = reach{}
		n.net.Add(source.Frame{At: at, Err: source.ErrUnavailable})
		n.engine.Apply(model.Batch{Docker: true, Readings: []model.Reading{{Name: "host", Kind: "system", State: model.Unknown, Detail: "SSH unavailable"}}}, at)
		for _, db := range n.profile.Checks.Databases {
			n.engine.Apply(model.Batch{Readings: []model.Reading{{Name: db.Name, Kind: "db", State: model.Unknown, Detail: "SSH unavailable"}}}, at)
		}
		n.files = listing{Rel: n.wanted, Problem: "SSH unavailable"}
	}
	if u.remote != nil {
		n.remoteData(*u.remote, at)
	}
	if u.result != "" {
		n.event(model.Info, "action", u.result, at)
	}
}
func (n *node) name() string { return n.profile.Name }
func (n *node) transport() string {
	if n.demo && n.name() == "Ubuntu-Demo" {
		return "SSH (simulated)"
	}
	if n.profile.SSH != "" {
		return "SSH"
	}
	return "Local"
}
func (n *node) filePath() string {
	if n.profile.Platform == "windows" {
		root := n.profile.Directory
		if root == "/" {
			root = "SystemDrive:\\"
		}
		if n.files.Rel == "." {
			return root
		}
		return strings.TrimRight(root, "/\\") + "\\" + strings.ReplaceAll(n.files.Rel, "/", "\\")
	}
	if n.profile.SSH == "" {
		return filepath.Join(n.profile.Directory, n.files.Rel)
	}
	if n.files.Rel == "." {
		return n.profile.Directory
	}
	return strings.TrimRight(n.profile.Directory, "/") + "/" + filepath.ToSlash(n.files.Rel)
}
func readableDuration(seconds int64) string {
	if seconds < 1 {
		return "—"
	}
	if seconds >= 86400 {
		return fmt.Sprintf("%dd %02dh", seconds/86400, seconds/3600%24)
	}
	return fmt.Sprintf("%dh %02dm", seconds/3600, seconds/60%60)
}
