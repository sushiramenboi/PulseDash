package ui

import (
	"fmt"
	"pulsedash/internal/netprobe/stream"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	base   = "12;17;26"
	panel  = "21;30;43"
	panel2 = "27;39;54"
	ink    = "233;240;249"
	muted  = "148;167;190"
	gold   = "255;193;84"
	cyan   = "88;211;237"
	mint   = "104;226;167"
	red    = "255;124;122"
	edge   = "55;72;91"
)

type piece struct{ color, text string }
type canvas struct {
	width, height int
	color         bool
	rows          []string
}

func cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= w {
		return s
	}
	return string([]rune(s)[:w])
}
func pad(s string, width int) string {
	s = cut(s, width)
	return s + strings.Repeat(" ", max(0, width-utf8.RuneCountInString(s)))
}
func (c *canvas) line(bg string, parts ...piece) {
	if len(c.rows) >= c.height {
		return
	}
	var s strings.Builder
	if c.color {
		s.WriteString("\x1b[48;2;" + bg + "m")
	}
	s.WriteString("  ")
	space := c.width - 4
	for _, p := range parts {
		if space <= 0 {
			break
		}
		str := cut(p.text, space)
		if c.color {
			s.WriteString("\x1b[38;2;" + p.color + "m")
		}
		s.WriteString(str)
		space -= utf8.RuneCountInString(str)
	}
	s.WriteString(strings.Repeat(" ", space+2))
	if c.color {
		s.WriteString("\x1b[0m")
	}
	c.rows = append(c.rows, s.String())
}
func (c *canvas) text(fg, text string) { c.line(base, piece{fg, text}) }
func (c *canvas) split(bg, fg1, s1, fg2, s2 string) {
	n := c.width - 4 - utf8.RuneCountInString(s2)
	if n < 1 {
		c.text(fg1, s1)
		return
	}
	c.line(bg, piece{fg1, pad(s1, n)}, piece{fg2, s2})
}
func (c *canvas) blank()    { c.line(base) }
func (c *canvas) left() int { return c.height - len(c.rows) }

func (v *View) Render(width, height int) []string {
	c := &canvas{width: min(width, 240), height: min(height, 100), color: v.Color}
	if width < 4 || height < 1 {
		return nil
	}
	m := v.M
	mode, fg := "● LIVE", mint
	if !v.Cursor.IsZero() {
		mode, fg = "Ⅱ REWIND", gold
	}
	label := "LOCAL DEVICE"
	if v.HostLabel != "" {
		label = v.HostLabel
	}
	if v.Info.Simulated {
		label = "DEMO / SIMULATED"
	}
	if v.Cursor.IsZero() && (m.LastErr != nil || m.Current() == nil || (!m.Current().Latest.Valid() && m.Current().Latest.Missing != "Waiting for two readings")) {
		mode, fg = "NO DATA", red
	}
	if width < 64 || height < 17 {
		c.text(gold, "NETSCOPE   "+label)
		c.text(muted, "Use a 64 × 17 or larger terminal")
		if t := m.Current(); t != nil && t.Latest.Valid() {
			c.text(ink, t.Link.Name+" · current")
			c.text(cyan, "↓ "+Speed(t.Latest.Down()))
			c.text(gold, "↑ "+Speed(t.Latest.Up()))
		}
		c.text(muted, "q quit")
		return c.rows
	}
	end := v.End()
	name := m.Selected
	if name == "" {
		name = "No interface"
	}
	if v.Info.Simulated {
		fg = gold
	}
	c.split(panel2, gold, "◈  NETSCOPE    "+label, fg, mode+"   "+end.Format("15:04:05"))
	items := []string{"1 Overview", "2 Interfaces", "3 Activity", "9 Rewind", "D Doctor", "? Help"}
	tabs := make([]piece, 0, len(items))
	for i, item := range items {
		col := muted
		if v.Page == Page(i) {
			col = gold
			item = "[" + item[2:] + "]"
		}
		if width < 73 {
			item = []string{"1 Home", "2 Links", "3 Log", "9 Back", "D Info", "? Keys"}[i]
			if v.Page == Page(i) {
				item = "[" + item[2:] + "]"
			}
		}
		tabs = append(tabs, piece{col, item + "  "})
	}
	c.line(panel, tabs...)
	c.text(edge, strings.Repeat("─", c.width-4))
	c.height-- // reserve the final row for keyboard hints
	hint := "Space pause    ← → seek    [ ] span    P peak    ? keys    Q quit"
	if width < 73 {
		hint = "Space pause   ← → seek   [ ] span   P peak   Q quit"
	}
	if !v.Cursor.IsZero() {
		hint = "← → 5s   ↑ ↓ 1s   [ ] span   L live   Q quit"
	}
	switch v.Page {
	case Interfaces:
		v.interfaces(c)
		hint = "↑ ↓ select    Enter monitor    1 home    Q quit"
	case Doctor:
		v.doctor(c, name)
		hint = "1 overview    2 interfaces    ? keys    Q quit"
	case Help:
		v.help(c)
		hint = "1 overview    Q quit"
	default:
		if t := m.Current(); t == nil {
			c.text(red, "No usable interface selected.")
			c.text(ink, "Open 2 Interfaces to choose a link, or run netscope doctor.")
			c.text(muted, "Run netscope demo for offline simulated readings.")
		} else {
			v.points = t.Window(v.points, end, v.Window)
			stats := stream.Analyze(v.points)
			if v.Page == Activity {
				v.activity(c, name, stats)
			} else {
				v.overview(c, name, end, stats)
			}
		}
	}
	for c.left() > 0 {
		c.blank()
	}
	c.height++
	c.line(panel2, piece{ink, hint})
	return c.rows
}

func (v *View) overview(c *canvas, name string, end time.Time, s stream.Stats) {
	var p stream.Point
	if len(v.points) > 0 {
		p = v.points[len(v.points)-1]
	}
	info := "WINDOW  " + Duration(v.Window)
	if v.Cursor.IsZero() {
		info += "   •   " + Duration(v.M.Period) + " sample"
	} else {
		info += "   •   " + Duration(v.M.At.Sub(end)) + " ago"
	}
	c.split(base, ink, "INTERFACE  "+name, muted, info)
	if c.height >= 21 {
		c.blank()
	}
	down, up := "—", "—"
	if p.Valid() {
		down = Speed(p.Down())
		up = Speed(p.Up())
	}
	total := "—"
	if s.Count > 0 {
		total = Bytes(s.RX + s.TX)
	}
	cell := (c.width - 4) / 3
	c.line(panel, piece{cyan, pad("↓  DOWNLOAD", cell)}, piece{gold, pad("↑  UPLOAD", cell)}, piece{muted, "OBSERVED TOTAL"})
	c.line(panel, piece{ink, pad("   "+down, cell)}, piece{ink, pad("   "+up, cell)}, piece{ink, total})
	if c.height >= 21 {
		c.blank()
	}
	rows := min(8, max(1, (c.left()-8)/2))
	for _, upload := range []bool{false, true} {
		col, title, peak, avg := cyan, "↓ IN", s.PeakIn, s.AvgDown()
		if upload {
			col, title, peak, avg = gold, "↑ OUT", s.PeakOut, s.AvgUp()
		}
		details := "Insufficient readings"
		if peak.Valid() {
			value := peak.Down()
			if upload {
				value = peak.Up()
			}
			details = fmt.Sprintf("avg %s   peak %s", Speed(avg), Speed(value))
			if c.width >= 78 {
				details += " at " + peak.At.Format("15:04:05")
			}
		}
		c.split(base, col, title, muted, details)
		bars := stream.Plot(v.points, end, v.Window, c.width-4, upload)
		for _, row := range Graph(bars, rows) {
			c.text(col, row)
		}
	}
	c.split(base, muted, "−"+Duration(v.Window), muted, "· missing    ─ idle     "+end.Format("15:04:05"))
	if c.left() >= 5 {
		c.blank()
	}
	if !p.Valid() {
		msg := p.Missing
		if msg == "" {
			msg = "Waiting for data"
		}
		c.line(panel, piece{gold, "!  " + msg})
	} else {
		c.line(panel, piece{ink, Summary(s, name)})
	}
	if !v.Cursor.IsZero() && c.left() > 0 {
		c.text(gold, "AT CURSOR   "+p.At.Format("15:04:05.000")+"   "+Describe(p))
		if c.left() > 0 && p.Valid() {
			c.text(muted, fmt.Sprintf("Evidence    %d bytes in    %d bytes out    %d errors", p.RX, p.TX, p.Errors))
		}
	} else if c.left() > 0 {
		notice := "Only this interface is counted. See 3 Activity for changes."
		col := muted
		for i := len(v.points) - 1; i >= 0; i-- {
			a := v.points[i]
			if a.Alert != "" || a.Errors > 0 {
				notice = a.At.Format("15:04:05") + "   " + Describe(a)
				col = gold
				break
			}
		}
		c.text(col, notice)
	}
	if c.left() > 0 {
		c.split(base, muted, fmt.Sprintf("Missing samples %d   •   Queue drops %d", s.Gaps, v.M.Missed), muted, "RAM only  /  15m")
	}
	if c.left() > 0 && !v.Cursor.IsZero() {
		c.text(mint, "Collection continues while you review this window.")
	}
}

func (v *View) interfaces(c *canvas) {
	c.split(base, ink, "CHOOSE ONE INTERFACE", muted, "Current  "+v.M.Selected)
	c.text(muted, "The default route is suggested. Interfaces are never summed.")
	c.blank()
	c.line(panel, piece{muted, fmt.Sprintf("   %-16s%-12s%13s%14s", "LINK", "STATE", "DOWNLOAD", "UPLOAD")})
	limit := max(1, c.left()-1)
	v.Row = max(0, min(v.Row, len(v.M.Links)-1))
	start := min(max(0, v.Row-limit/2), max(0, len(v.M.Links)-limit))
	for i := start; i < min(len(v.M.Links), start+limit); i++ {
		l := v.M.Links[i]
		prefix, fg, bg := "   ", ink, base
		if i == v.Row {
			prefix, fg, bg = "▶  ", base, cyan
		}
		down, up := "—", "—"
		if t := v.M.Tracks[l.Name]; t != nil && t.Latest.Valid() {
			down, up = Speed(t.Latest.Down()), Speed(t.Latest.Up())
		}
		state := LinkState(l)
		if v.M.Tracks[l.Name] == nil {
			state = "untracked"
		}
		c.line(bg, piece{fg, fmt.Sprintf("%s%-16s%-12s%13s%14s", prefix, cut(l.Name, 15), state, down, up)})
	}
	c.text(muted, fmt.Sprintf("Showing %d–%d of %d links    •    %d outside track limit", min(start+1, len(v.M.Links)), min(len(v.M.Links), start+limit), len(v.M.Links), v.M.Omitted))
}

func (v *View) activity(c *canvas, name string, s stream.Stats) {
	c.split(base, ink, "ACTIVITY  /  "+name, muted, "Last "+Duration(v.Window))
	c.text(muted, "Short-term changes are observations. A cause is unknown.")
	c.line(panel, piece{ink, fmt.Sprintf("%d rate changes   •   %d interface errors   •   %d missing samples", s.Alerts, s.Errors, s.Gaps)})
	if s.Count > 0 {
		c.text(cyan, s.PeakIn.At.Format("15:04:05")+"   Download peak   "+Speed(s.PeakIn.Down()))
		c.text(gold, s.PeakOut.At.Format("15:04:05")+"   Upload peak     "+Speed(s.PeakOut.Up()))
	}
	c.blank()
	c.text(muted, "TIME       RECENT CHANGES")
	any := false
	for i := len(v.points) - 1; i >= 0 && c.left() > 0; i-- {
		p := v.points[i]
		if p.Alert == "" && p.Errors == 0 && p.Missing == "" {
			continue
		}
		if p.Missing != "" && i < len(v.points)-1 && v.points[i+1].Missing == p.Missing {
			continue
		}
		c.text(ink, p.At.Format("15:04:05")+"   "+Describe(p))
		any = true
	}
	if !any {
		c.text(muted, "No flagged changes in this window.")
	}
}
func (v *View) doctor(c *canvas, name string) {
	c.split(base, ink, "MONITORING COVERAGE", muted, name)
	c.text(muted, "Read-only • No router access or active network checks")
	for _, x := range Capabilities(v.Info, v.M) {
		color := muted
		if x.State == "Ready" {
			color = mint
		} else if x.State == "Waiting" || x.State == "Unavailable" {
			color = gold
		}
		if c.height >= 21 || c.width < 88 && c.height >= 19 {
			c.line(panel, piece{ink, pad(x.Feature, 22)}, piece{color, x.State})
			c.text(muted, x.Detail)
		} else {
			c.line(base, piece{ink, pad(x.Feature, 20)}, piece{color, pad(x.State, 14)}, piece{muted, x.Detail})
		}
	}
	c.text(muted, fmt.Sprintf("Queue drops %d    Out of order %d    Untracked %d", v.M.Missed, v.M.OutOfOrder, v.M.Omitted))
}
func (v *View) help(c *canvas) {
	c.text(ink, "KEYBOARD")
	for _, pair := range [][2]string{
		{"1 / 2 / 3", "Live overview / interfaces / activity"},
		{"9 or Space", "Freeze the view while collection continues"},
		{"← / →", "Jump by five seconds"},
		{"↑ / ↓", "Step one second or select an interface"},
		{"[ / ]", "Change the displayed time span"},
		{"P", "Jump to this window’s download peak"},
		{"L or Esc", "Return to the live overview"},
		{"D", "See available and missing capabilities"},
		{"Q or Ctrl-C", "Quit and discard session history"},
	} {
		c.line(base, piece{gold, pad(pair[0], 15)}, piece{ink, pair[1]})
	}
	c.text(muted, "Charts scale independently. Each bar shows a peak.")
	c.text(muted, "Rates use bits per second. Totals use decimal bytes.")
}
