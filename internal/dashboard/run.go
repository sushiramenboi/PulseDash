package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"pulsedash/internal/model"
	"pulsedash/internal/tui"
	"runtime"
	"slices"
	"syscall"
	"time"
	"unicode/utf8"
)

func Run(args []string) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") || len(args) > 0 && args[0] == "help" {
		fmt.Println(help)
		return 0
	}
	if slices.Contains(args, "--version") || len(args) > 0 && args[0] == "version" {
		fmt.Println("PulseDash", Version, runtime.GOOS, runtime.GOARCH)
		return 0
	}
	o, err := parse(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		return 2
	}
	if o.command == "validate" {
		fmt.Printf("Valid · %d host(s). No connections made.\n", len(o.hosts))
		return 0
	}
	if o.command == "servers" {
		for _, p := range o.hosts {
			method := "Local"
			if p.SSH != "" {
				method = "SSH"
			}
			fmt.Printf("%-24s %s\n", p.Name, method)
		}
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()
	once := o.once || o.asJSON || !tui.Interactive()
	if o.command == "connect" && o.direct == "" && once {
		fmt.Fprintln(os.Stderr, "pulse: select a server in a terminal or pass a saved name")
		return 2
	}
	if !once && o.picker {
		err = selectSessions(ctx, o)
	} else {
		err = runSession(ctx, o, once, !once && o.login)
		if errors.Is(err, errPicker) && !once {
			home, _ := parse(nil)
			home.picker = true
			home.color = o.color
			home.allow = o.allow
			home.skipDiscovery = o.skipDiscovery
			err = selectSessions(ctx, home)
		}
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		return 1
	}
	return 0
}

var errPicker = errors.New("return to host selection")

func selectSessions(ctx context.Context, baseOpts options) error {
	b, err := loadBook()
	if err != nil {
		return err
	}
	m := picker{book: b, color: paint(baseOpts.color)}
	m.refresh("")
	for ctx.Err() == nil {
		o, ok, e := m.choose(ctx, baseOpts)
		if e != nil || !ok {
			return e
		}
		e = runSession(ctx, o, false, !o.demo)
		if e == nil {
			return nil
		}
		if !errors.Is(e, errPicker) {
			m.status = clean(e.Error())
		} else {
			m.status = ""
		}
	}
	return nil
}
func runSession(parent context.Context, o options, once, login bool) error {
	ctx, cancel := context.WithCancel(parent)
	o.hosts = slices.Clone(o.hosts)
	var releases []func()
	started := false
	defer func() {
		cancel()
		if !started {
			for _, host := range o.hosts {
				if host.live != nil {
					host.live.stop()
				}
			}
		}
		for _, release := range releases {
			release()
		}
	}()
	for i, p := range o.hosts {
		if o.skipDiscovery {
			p.Discovery = "off"
		}
		if !o.demo {
			if e := p.validate("/"); e != nil {
				return e
			}
		}
		if login && p.SSH != "" {
			var release func()
			var e error
			if runtime.GOOS == "windows" {
				p, release, e = openInteractiveStream(ctx, p)
			} else {
				p, release, e = signIn(ctx, p)
			}
			releases = append(releases, release)
			if e != nil {
				return e
			}
		}
		o.hosts[i] = p
	}
	a := newApp(o, time.Now())
	ch := make(chan update, 128)
	jobs := 0
	if !o.demo {
		jobs = startSources(ctx, o.hosts, once, ch)
		started = true
	}
	if once {
		return a.snapshot(ctx, ch, jobs)
	}
	return a.interactive(ctx, ch)
}

type overview struct {
	Suggestions    []candidate `json:"suggestions,omitempty"`
	DiscoveryIssue string      `json:"discovery_issue,omitempty"`
	Platform       string      `json:"platform,omitempty"`
	Name           string      `json:"name"`
	Method         string      `json:"method"`
	Problem        string      `json:"problem,omitempty"`
	Alerts         int         `json:"alerts"`
	Interface      string      `json:"interface,omitempty"`
	RX             *float64    `json:"rx_mbps"`
	TX             *float64    `json:"tx_mbps"`
	Frame          model.Frame `json:"frame"`
}

func (a *app) report() []overview {
	out := make([]overview, 0, len(a.nodes))
	for _, n := range a.nodes {
		platform := n.profile.Platform
		if n.profile.SSH == "" && !n.demo {
			platform = runtime.GOOS
		}
		v := overview{Platform: platform, Suggestions: n.suggestions(), DiscoveryIssue: clean(n.inventory.ListenerIssue), Name: n.name(), Method: n.transport(), Problem: n.fault, Alerts: n.alerts(), Interface: n.net.Selected, Frame: n.tl.Latest()}
		if t := n.net.Current(); t != nil && t.Latest.Valid() {
			x, y := t.Latest.Down(), t.Latest.Up()
			v.RX = &x
			v.TX = &y
		}
		out = append(out, v)
	}
	return out
}
func (a *app) snapshot(ctx context.Context, ch <-chan update, jobs int) error {
	for jobs > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case u := <-ch:
			if u.done {
				jobs--
				continue
			}
			a.nodes[u.index].apply(u, time.Now())
		}
	}
	if !a.o.demo {
		a.tick(time.Now())
	}
	if a.o.asJSON {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Demo  bool       `json:"demo"`
			Hosts []overview `json:"hosts"`
		}{a.o.demo, a.report()})
	}
	a.o.color = false
	for _, l := range a.render(a.o.width, a.o.height) {
		fmt.Println(l)
	}
	return nil
}

// Buffer split arrow sequences. A solitary Escape is released on an idle read.
func decode(pending *string, b []byte) []string {
	s := *pending + string(b)
	*pending = ""
	var out []string
	for len(s) > 0 {
		if s[0] == 27 {
			if len(s) == 1 && len(b) > 0 {
				*pending = s
				break
			}
			if len(s) > 1 && (s[1] == '[' || s[1] == 'O') {
				k := 2
				for k < len(s) && (s[k] < 0x40 || s[k] > 0x7e) {
					k++
				}
				if k == len(s) {
					if len(b) > 0 && len(s) <= 24 {
						*pending = s
					}
					break
				}
				if v := map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left"}[s[k]]; v != "" {
					out = append(out, v)
				}
				s = s[k+1:]
				continue
			}
			out = append(out, "esc")
			s = s[1:]
			continue
		}
		if !utf8.FullRuneInString(s) && len(b) > 0 {
			*pending = s
			break
		}
		r, size := utf8.DecodeRuneInString(s)
		out = append(out, string(r))
		s = s[size:]
	}
	return out
}
func (a *app) interactive(ctx context.Context, ch chan update) error {
	screen, err := tui.OpenTimed()
	if err != nil {
		return err
	}
	defer func() {
		if screen != nil {
			screen.Close()
		}
	}()
	var pending string
	var b [128]byte
	var w, h int
	next := time.Now().Add(time.Second)
	dirty := true
	for ctx.Err() == nil {
		for i := 0; i < 128; i++ {
			select {
			case u := <-ch:
				if !u.done {
					node := a.nodes[u.index]
					node.apply(u, time.Now())
					if u.result != "" {
						a.busy = false
						a.notice(u.result)
					}
					if u.dir != nil || u.result != "" || u.remote != nil || u.fault != "" {
						dirty = true
					}
				}
			default:
				i = 128
			}
		}
		if now := time.Now(); !now.Before(next) {
			a.tick(now)
			next = now.Add(time.Second)
			dirty = true
		}
		nw, nh := tui.Size()
		if nw != w || nh != h {
			w, h = nw, nh
			dirty = true
		}
		if dirty {
			screen.Draw(a.render(w, h))
			a.armed = a.pending != nil && w >= 60 && h >= 16 && width(a.footer(false, w)) < min(241, w)
			dirty = false
		}
		count, err := tui.ReadTimed(b[:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
	input:
		for _, key := range decode(&pending, b[:count]) {
			dirty = true
			switch e := a.key(ctx, key, ch); e {
			case selectHost:
				return errPicker
			case quit:
				return nil
			case shell, transfer:
				screen.Close()
				screen = nil
				err := child(ctx, a.current().profile, e)
				if ctx.Err() != nil {
					return nil
				}
				if err != nil {
					a.notice("Session ended with an error · verify host and permissions")
				} else {
					a.notice("Session closed")
				}
				screen, err = tui.OpenTimed()
				if err != nil {
					return err
				}
				pending = ""
				break input
			}
		}
	}
	return nil
}
