package tui

import (
	"cmp"
	"fmt"
	"pulsedash/internal/model"
	"slices"
	"strings"
	"time"
	"unicode"
)

var Tabs = []string{"Overview", "Host", "Web", "Docker", "DB", "Logs", "Incidents", "Rewind", "Map"}

type View struct {
	HostLabel                             string
	Replay, Lab, Recording                bool
	Tab                                   int
	Demo, Color                           bool
	Service, Query                        string
	editing, errorsOnly, sortByTime, help bool
	index                                 int
	detail                                string
	pinned                                model.Timeline
	cursor                                time.Time
}

func (v *View) Pin(t model.Timeline) {
	if len(v.pinned.Frames) == 0 {
		v.pinned = t
		v.cursor = t.Latest().At
	}
}
func (v *View) step(t model.Timeline, n int) {
	if len(t.Frames) == 0 {
		return
	}
	v.Pin(t)
	v.cursor = v.cursor.Add(time.Duration(n) * time.Second)
	if v.cursor.Before(v.pinned.Frames[0].At) {
		v.cursor = v.pinned.Frames[0].At
	}
	if v.cursor.After(v.pinned.Latest().At) {
		v.cursor = v.pinned.Latest().At
	}
}
func (v *View) data(t model.Timeline) model.Timeline {
	if len(v.pinned.Frames) > 0 {
		return v.pinned.Through(v.cursor).Grouped()
	}
	return t.Grouped()
}
func (v *View) resume() { v.pinned = model.Timeline{}; v.cursor = time.Time{} }
func (v *View) services(t model.Timeline) []model.Reading {
	rows := make([]model.Reading, 0)
	kind := []string{"", "", "web", "docker", "db", "", "", "", ""}[v.Tab]
	for _, r := range t.Latest().Readings {
		if r.Kind == "system" || kind != "" && r.Kind != kind || v.Service != "" && r.Name != v.Service && r.Name != "log/"+v.Service {
			continue
		}
		rows = append(rows, r)
	}
	rank := func(r model.Reading) float64 {
		if v.sortByTime {
			if r.Container != nil {
				return r.Container.CPU
			}
			return r.Latency
		}
		switch r.State {
		case model.Down:
			return 4
		case model.Slow:
			return 3
		case model.Denied, model.Limited, model.Rejected:
			return 2.5
		case model.Unknown:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(rows, func(a, b model.Reading) int { return cmp.Compare(rank(b), rank(a)) })
	return rows
}

func (v *View) events(t model.Timeline) []model.Event {
	out := make([]model.Event, 0, len(t.Events))
	q := strings.ToLower(v.Query)
	for i := len(t.Events) - 1; i >= 0; i-- {
		x := t.Events[i]
		if v.errorsOnly && x.Level == model.Info || v.Service != "" && v.Service != x.Source {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(x.Source+" "+x.Message), q) {
			continue
		}
		out = append(out, x)
	}
	return out
}
func (v *View) limit(t model.Timeline) int {
	switch v.Tab {
	case 5:
		return len(v.events(t))
	case 6:
		return len(t.Incidents)
	case 8:
		return len(graphNodes(t))
	case 1, 7:
		return 0
	}
	return len(v.services(t))
}

func (v *View) Key(key string, t model.Timeline) bool {
	if key == "\x03" || key == "\x04" {
		return true
	}
	if v.editing {
		switch key {
		case "\r", "\n":
			v.editing = false
		case "esc":
			v.editing = false
			v.Query = ""
		case "\x7f", "\b":
			if v.Query != "" {
				x := []rune(v.Query)
				v.Query = string(x[:len(x)-1])
			}
		default:
			if len([]rune(key)) == 1 && len(v.Query) < 64 && unicode.IsPrint([]rune(key)[0]) {
				v.Query += key
			}
		}
		return false
	}
	if key == "q" {
		return true
	}
	if key == "?" {
		v.help = !v.help
		return false
	}
	if v.help {
		v.help = false
		return false
	}
	if key == "esc" {
		if v.detail != "" {
			v.detail = ""
		} else if v.Query != "" || v.Service != "" || v.errorsOnly {
			v.Query = ""
			v.Service = ""
			v.errorsOnly = false
			v.index = 0
		} else {
			v.resume()
		}
		return false
	}
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' || key == "\t" {
		if key == "\t" {
			v.Tab = (v.Tab + 1) % len(Tabs)
		} else {
			v.Tab = int(key[0] - '1')
		}
		v.index = 0
		v.detail = ""
		if v.Tab == 8 && len(v.data(t).Incidents) > 0 {
			x := v.data(t)
			v.focusMap(x, x.Incidents[len(x.Incidents)-1].Source)
		}
		if v.Tab == 7 {
			v.Pin(t)
		}
		return false
	}
	current := v.data(t)
	switch key {
	case "j", "down":
		v.index = min(v.index+1, max(0, v.limit(current)-1))
	case "k", "up":
		v.index = max(0, v.index-1)
	case "l":
		v.resume()
	case " ":
		if len(v.pinned.Frames) > 0 {
			v.resume()
		} else {
			v.Pin(t)
		}
	case "r":
		v.Tab = 7
		v.detail = ""
		v.index = 0
		v.step(t, -10)
	case "left", "h":
		v.step(t, -1)
	case "right":
		v.step(t, 1)
	case "[":
		v.step(t, -10)
	case "]":
		v.step(t, 10)
	case "g":
		var name string
		if v.detail != "" {
			name = v.detail
		} else if v.Tab == 6 && v.index < len(current.Incidents) {
			name = current.Incidents[len(current.Incidents)-1-v.index].Source
		} else if rows := v.services(current); v.index < len(rows) {
			name = rows[v.index].Name
		}
		v.focusMap(current, name)
	case "s":
		v.sortByTime = !v.sortByTime
		v.index = 0
	case "/":
		v.editing = true
		v.Tab = 5
		v.index = 0
		v.detail = ""
	case "e":
		v.Tab = 5
		v.errorsOnly = !v.errorsOnly
		v.detail = ""
		v.index = 0
	case "f":
		if v.detail != "" {
			v.Service = strings.TrimPrefix(v.detail, "log/")
			v.Tab = 5
			v.detail = ""
		} else if v.Tab == 8 && v.index < len(graphNodes(current)) {
			v.Service = graphNodes(current)[v.index]
			v.Tab = 5
		} else if v.Service != "" {
			v.Service = ""
		} else if v.Tab == 5 {
			ev := v.events(current)
			if v.index < len(ev) {
				v.Service = ev[v.index].Source
			}
		} else {
			rows := v.services(current)
			if v.index < len(rows) {
				v.Service = strings.TrimPrefix(rows[v.index].Name, "log/")
				v.Tab = 5
				v.detail = ""
			}
		}
		v.index = 0
	case "\r", "\n":
		if v.detail != "" {
			v.detail = ""
			break
		}
		if v.Tab == 8 {
			nodes := graphNodes(current)
			if v.index < len(nodes) {
				if _, ok := current.Latest().Find(nodes[v.index]); ok {
					v.detail = nodes[v.index]
				}
			}
			break
		}
		if v.Tab == 6 && v.index < len(current.Incidents) {
			i := current.Incidents[len(current.Incidents)-1-v.index]
			v.Pin(t)
			v.cursor = i.At
			for _, frame := range v.pinned.Frames {
				if !frame.At.Before(i.At) {
					v.cursor = frame.At
					break
				}
			}
			v.Tab = 7
			v.index = 0
			break
		}
		if v.Tab == 0 || v.Tab >= 2 && v.Tab <= 4 {
			rows := v.services(current)
			if v.index < len(rows) {
				v.detail = rows[v.index].Name
			}
		}
	}
	return false
}

func bytesText(v float64) string {
	if v < 0 {
		return "—"
	}
	units := []string{"B", "K", "M", "G", "T"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f%s", v, units[i])
	}
	return fmt.Sprintf("%.1f%s", v, units[i])
}
func latency(n float64) string {
	if n < 0 {
		return "—"
	}
	if n > 999 {
		return fmt.Sprintf("%.2fs", n/1000)
	}
	return fmt.Sprintf("%.1fms", n)
}
func percent(n float64) string {
	if n < 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", n)
}
func unit(r model.Reading) string {
	if r.Container != nil {
		return percent(r.Container.CPU)
	}
	if r.Kind == "web" || r.Kind == "db" {
		return latency(r.Latency)
	}
	return "—"
}
