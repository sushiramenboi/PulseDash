package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"pulsedash/internal/collect"
	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

type checkDialog struct {
	item        candidate
	path, issue string
	shown       bool
}

func (a *app) configure(item candidate) {
	switch {
	case a.o.demo || a.frozen != nil || a.current().fault != "":
		a.notice("Choose a live, connected host first")
	case item.Port == 0 || item.Bind == "internal":
		a.notice("No host port · configure a reachable endpoint separately")
	case item.Bind == "bound":
		a.notice("Bound to a specific address · add its URL in the profile")
	default:
		a.check = &checkDialog{item: item, path: "/"}
	}
}

func (a *app) checkScreen(c paint, w, h int) []string {
	v := a.check
	rows := a.header(c, w)
	body := []string{"", "Host     " + a.current().name(), "Source   " + v.item.Name, ""}
	if v.item.Kind == "web" {
		body = append(body, "GET  "+strings.TrimSuffix(v.item.address(), "/"), c.highlight(v.path+"▏", w-4),
			"Type a path · Tab switches HTTP / HTTPS")
	} else {
		body = append(body, c.highlight(v.item.address(), w-4), "Database greeting only · no credentials or SQL")
	}
	body = append(body, "", "Every 30s on this host until you leave the session.", c.fg(amber, v.issue))
	v.shown = true
	rows = append(rows, c.box(w, h-3, "Monitor a detected service", body, false)...)
	return append(rows, c.fg(mint, " Enter  Start check    Esc  Cancel"))
}

func validPath(s string) bool {
	if len(s) > 240 || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "?#\\") {
		return false
	}
	for _, r := range s {
		if r < 33 || r > 126 {
			return false
		}
	}
	u, e := url.ParseRequestURI(s)
	return e == nil && u.Host == "" && u.Scheme == ""
}

func (a *app) checkKey(ctx context.Context, k string, ch chan<- update) {
	d := a.check
	d.issue = ""
	switch k {
	case "esc":
		a.check = nil
	case "\n", "\r":
		if !d.shown {
			return
		}
		if d.item.Kind == "web" && !validPath(d.path) {
			d.issue = "Use a path such as /health, without a query"
			return
		}
		n := a.current()
		if n.demo || a.frozen != nil || n.fault != "" || !slices.ContainsFunc(n.suggestions(), func(c candidate) bool {
			return c.Name == d.item.Name && c.Port == d.item.Port && c.Kind == d.item.Kind && c.Bind == d.item.Bind
		}) {
			a.check = nil
			a.notice("Service changed · reselect it")
			return
		}
		if len(n.started) >= 16 {
			d.issue = "Maximum of 16 active session checks"
			return
		}
		a.check = nil
		s := d.item
		n.started[s.Port] = s
		name := fmt.Sprintf("%s-%d", s.Engine, s.Port)
		for suffix := 2; ; suffix++ {
			_, exists := n.tl.Latest().Find(name)
			if !exists && !slices.ContainsFunc(n.profile.Checks.Targets, func(t config.Target) bool { return t.Name == name }) && !slices.ContainsFunc(n.profile.Checks.Databases, func(t config.Database) bool { return t.Name == name }) {
				break
			}
			name = fmt.Sprintf("%s-%d-%d", s.Engine, s.Port, suffix)
		}
		a.row = 0
		a.notice("Checking " + name + " on " + n.name() + " every 30s")
		send := sendTo(ctx, a.selected, ch)
		p := n.profile
		go every(ctx, 30*time.Second, false, func() bool {
			reading := monitorOne(ctx, p, s, d.path, name)
			reading.ValidFor = 70 * time.Second
			return send(update{batch: &model.Batch{Readings: []model.Reading{reading}}})
		})
	case "\t":
		if d.item.Kind == "web" {
			if d.item.Engine == "http" {
				d.item.Engine = "https"
			} else {
				d.item.Engine = "http"
			}
		}
	case "\x15":
		d.path = "/"
	case "\x7f", "\b":
		if len(d.path) > 1 {
			d.path = d.path[:len(d.path)-1]
		}
	default:
		// The field starts with a slash. Accept both "health" and "/health".
		if d.path == "/" && k == "/" {
			return
		}
		if d.item.Kind == "web" && len(k) == 1 && k[0] > 32 && k[0] < 127 && len(d.path) < 240 {
			d.path += k
		}
	}
}

type checkReply struct {
	Status  int
	Latency float64
	Ready   bool
	Problem string
}

func monitorOne(parent context.Context, p Profile, s candidate, path, name string) model.Reading {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	if p.SSH == "" {
		return collect.CheckLocal(ctx, s.Engine, s.ip(), s.Port, path, name)
	}
	r := model.Reading{Name: name, Kind: s.Kind, Latency: -1, State: model.Unknown, Detail: "SSH check unavailable"}
	cmd := remoteCmd(ctx, p, "check", path, action{Kind: s.Bind, ID: strconv.Itoa(s.Port), Verb: s.Engine}, true)
	b, err := output(cmd)
	var v checkReply
	if err != nil || json.Unmarshal(b, &v) != nil {
		return r
	}
	r.Latency = v.Latency
	r.State = model.Down
	r.Detail = "No response on host loopback"
	if s.Kind == "web" {
		r.Web = &model.Web{OnServer: true, DNS: -1, Connect: -1, TLS: -1, FirstByte: -1, Status: v.Status}
		if v.Status >= 100 && v.Status < 600 {
			r.Web.Result, r.State, r.Detail = collect.Response(v.Status)
		}
		if v.Problem == "tls" {
			r.Detail = "TLS verification failed · use the site's DNS name"
		}
	} else {
		r.DB = &model.Database{Engine: s.Engine}
		if v.Ready {
			r.State = model.OK
			r.Detail = "Protocol ready · login untested"
		}
	}
	if r.State == model.OK && r.Latency >= 750 {
		r.State = model.Slow
		r.Detail += " · slow"
	}
	r.Detail += " · on server"
	return r
}
