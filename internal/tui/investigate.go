package tui

import (
	"fmt"
	"pulsedash/internal/model"
	"strings"
)

func (p *page) eventRows(ev []model.Event, selectable bool) {
	if len(ev) == 0 {
		p.line(p.paint(muted, "No matching events in this window."))
		return
	}
	start := 0
	if selectable {
		start = p.index
	}
	for i := start; i < len(ev) && p.room() > 0; i++ {
		x := ev[i]
		line := p.paint(muted, x.At.Format("15:04:05")) + "  " + pad(p.state(x.Level), 7) + pad(x.Source, min(22, p.width/4)) + x.Message
		if selectable {
			p.choice(line, i == p.index)
		} else {
			p.line(line)
		}
	}
}
func (p *page) logList() {
	events := p.events(p.t)
	label := "All sources"
	if p.Service != "" {
		label = p.Service
	}
	if p.errorsOnly {
		label += " · warnings and errors"
	}
	if p.Query != "" {
		label += " · /" + p.Query
	}
	p.title("Activity   "+label, fmt.Sprintf("%d events", len(events)))
	if len(events) > 0 {
		x := events[p.index]
		desc := "Observed " + x.At.Format("15:04:05.000")
		if !x.Origin.IsZero() {
			desc += " · source " + x.Origin.UTC().Format("15:04:05.000Z")
		}
		p.line(p.paint(muted, desc) + "   " + p.paint(bright, x.Source))
		// Wrap the selected event separately from the compact log rows.
		msg := []rune(x.Message)
		for n := 0; n < min(4, p.height/6) && len(msg) > 0; n++ {
			k := min(len(msg), p.width)
			p.line(string(msg[:k]))
			msg = msg[k:]
		}
		p.line(p.paint(muted, strings.Repeat("─", p.width)))
	}
	p.eventRows(events, true)
}

func (p *page) incidentList() {
	inc := p.t.Incidents
	p.title("Incidents", fmt.Sprintf("%d in the last minute", len(inc)))
	if len(inc) == 0 {
		p.line("No new slow or failed checks in this window.")
		return
	}
	pick := len(inc) - 1 - p.index
	first := min(len(inc)-1, pick+2)
	for i := first; i >= 0 && i > first-min(5, p.height/5); i-- {
		x := inc[i]
		status := p.paint(red, "OBSERVED")
		if !x.Recovered.IsZero() {
			status = p.paint(green, "CLEARED")
		}
		p.choice(x.At.Format("15:04:05")+"  "+pad(x.Source, 18)+status+"  "+x.Symptom, i == pick)
	}
	p.line("")
	p.evidence(inc[pick])
	if p.Lab && p.room() >= 4 {
		p.line("")
		p.title("HTTP lab", "no network · staged clock")
		p.line("Storage returned 503. Catalog and storefront then returned 502.")
		p.line("Members returned 403 separately. Check [3] Web or [9] Map.")
	}
}
func (p *page) evidence(i model.Incident) {
	p.title("Investigation  ·  "+i.Source, i.At.Format("15:04:05"))
	if i.Recovered.IsZero() {
		p.line(i.Symptom)
	} else {
		p.pair(i.Symptom, p.paint(green, fmt.Sprintf("cleared after %.1fs", i.Recovered.Sub(i.At).Seconds())))
	}
	if len(i.Related) > 0 {
		p.line(p.paint(cyan, "Linked services   ") + strings.Join(i.Related, " · "))
	}
	if len(i.Evidence) == 0 {
		p.line("Insufficient related evidence. Check reachability and logs.")
		return
	}
	ranked := p.t.Rank(i)
	if len(ranked) > 0 {
		lead := ranked[0]
		p.line(p.paint(amber, "Inspect first   ") + strings.Join(lead.Path, " → "))
		reason := "log evidence"
		if lead.HasCheck {
			reason = "check evidence"
		}
		signals := "signals"
		if lead.Signals == 1 {
			signals = "signal"
		}
		p.line(p.paint(muted, fmt.Sprintf("  %s · %d %s · first %+.1fs · cause unconfirmed", reason, lead.Signals, signals, lead.First.Sub(i.At).Seconds())))
		if len(ranked) > 1 {
			var next []string
			for _, c := range ranked[1:] {
				next = append(next, c.Source)
			}
			p.line("Also inspect    " + strings.Join(next, " · "))
		}
	} else {
		p.line("No earlier dependency evidence. Cause unconfirmed.")
	}
	p.line(p.paint(muted, "Related observations · −20s to +5s · [g] map"))
	for _, v := range i.Evidence {
		p.line(p.paint(cyan, fmt.Sprintf("%+5.1fs", v.At.Sub(i.At).Seconds())) + "  " + pad(v.Source, 18) + v.Message)
	}

}

func (p *page) rewind() {
	frozen := p.pinned
	if len(frozen.Frames) == 0 {
		frozen = p.t
	}
	first, end := frozen.Frames[0].At, frozen.Latest().At
	at := p.t.Latest().At
	label := "collection continues"
	if p.Lab || p.Replay {
		label = "offline · l jumps to end"
	}
	p.title("System Rewind", label)
	p.pair(first.Format("15:04:05"), "cursor "+at.Format("15:04:05")+"   /   "+end.Format("15:04:05"))
	n := min(len(frozen.Frames), 60, p.width-22)
	span := max(0.001, end.Sub(first).Seconds())
	pos := max(0, min(n-1, int(at.Sub(first).Seconds()/span*float64(n-1))))
	p.line(strings.Repeat(" ", 11+pos) + p.paint(amber, "▼"))
	// The chart includes the whole pinned span. Numbers and evidence follow
	// the selected frame and cannot include observations after the cursor.
	fields := []string{"CPU", "RAM", "Web max", "DB waits", "Failures"}
	if p.Lab {
		fields = []string{"Web max", "Failures", "Restricted"}
	}
	for _, name := range fields {
		val := func(f model.Frame) float64 {
			switch name {
			case "CPU", "RAM":
				return field(name)(f)
			case "Web max":
				peak := -1.
				for _, r := range f.Readings {
					if r.Web != nil {
						peak = max(peak, r.Latency)
					}
				}
				return peak
			case "DB waits":
				wait := -1.
				for _, r := range f.Readings {
					if r.DB != nil && r.DB.Authenticated {
						wait = max(0., wait) + float64(r.DB.Waiting)
					}
				}
				return wait
			default:
				count := 0.
				for _, r := range f.Readings {
					if name == "Failures" && r.State == model.Down || name == "Restricted" && model.Restricted(r.State) {
						count++
					}
				}
				return count
			}
		}
		limit := 1.
		if name == "CPU" || name == "RAM" {
			limit = 100
		}
		points := make([]float64, n)
		for i := range points {
			points[i] = -1
		}
		for _, f := range frozen.Frames {
			k := max(0, min(n-1, int(f.At.Sub(first).Seconds()/span*float64(n-1))))
			points[k] = max(points[k], val(f))
			limit = max(limit, points[k])
		}
		var b strings.Builder
		for k, x := range points {
			ch := "·"
			if x >= 0 {
				ch = string([]rune("▁▂▃▄▅▆▇█")[min(7, int(7*x/limit))])
			}
			if k == pos {
				if p.Color {
					ch = p.paint(active, ch)
				} else {
					ch = "│"
				}
			} else if k > pos {
				ch = p.paint(muted, ch)
			} else {
				ch = p.paint(cyan, ch)
			}
			b.WriteString(ch)
		}
		x := val(p.t.Latest())
		s := fmt.Sprintf("%.0f", x)
		if x < 0 {
			s = "—"
		} else if name == "Web max" {
			s = latency(x)
		} else if name == "CPU" || name == "RAM" {
			s = percent(x)
		}
		p.line(pad(name, 11) + b.String() + "  " + p.paint(bright, s))
	}
	p.line("")
	if k := len(p.t.Incidents); k > 0 && p.room() >= 6 {
		p.evidence(p.t.Incidents[k-1])
	} else {
		p.title("Events at cursor", "← earlier   → later")
		p.eventRows(p.events(p.t), false)
	}
}

func (p *page) shortcuts() {
	p.title("Keyboard", "Esc closes this page")
	for _, s := range []string{
		"1–9 / Tab      Switch view",
		"↑ ↓ or k j     Select a service, event or incident",
		"Enter          Inspect service or jump to incident",
		"g / 9          Explore the dependency map",
		"s              Sort by status or latency / CPU",
		"/              Search log messages and sources",
		"f / e          Filter by selected source / warnings and errors",
		"Esc            Close detail or clear filters",
		"Space          Freeze or return to live",
		"r              Rewind 10 seconds",
		"← → / [ ]      Move 1 or 10 seconds in history",
		"l              Resume live updates",
		"q / Ctrl+C     Exit PulseCLI",
	} {
		p.line(s)
	}
	p.line("")
	if p.Replay || p.Lab {
		p.line("Offline viewing. Press l to return to the end of this window.")
	} else {
		p.line("The cursor can move across a frozen minute while collection continues.")
	}
	p.line("A dash means unavailable. Charts show peaks per time bucket.")
	p.line("An incident groups related observations. Causes remain unconfirmed.")
}
