package dashboard

import (
	"fmt"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/stream"
	netui "pulsedash/internal/netprobe/ui"
	"pulsedash/internal/tui"
	"strings"
	"time"
)

type app struct {
	o                          options
	nodes                      []*node
	selected, page, row, focus int
	pending                    *action
	check                      *checkDialog
	frozen                     *node
	classic                    *tui.View
	network                    *netui.View
	status                     string
	until                      time.Time
	busy, armed                bool
}

func newApp(o options, now time.Time) *app {
	a := &app{o: o, selected: o.selected, page: o.page, focus: 4}
	for i, p := range o.hosts {
		n := newNode(p, o.demo)
		if o.demo {
			n.files = demoFiles(p, ".")
			n.seq = -119
			for j := 119; j >= 0; j-- {
				n.simulate(i, now.Add(-time.Duration(j)*time.Second))
			}
		} else {
			n.event(model.Info, "pulse", "Monitoring "+p.Name, now)
			n.tick(now)
		}
		a.nodes = append(a.nodes, n)
	}
	return a
}
func (a *app) current() *node {
	if a.frozen != nil {
		return a.frozen
	}
	return a.nodes[a.selected]
}
func (a *app) tick(now time.Time) {
	for i, n := range a.nodes {
		if a.o.demo {
			n.simulate(i, now)
		} else {
			n.tick(now)
		}
	}
}
func (a *app) header(c paint, w int) []string {
	n := a.current()
	stamp := n.tl.Latest().At.Format("15:04:05")
	mode := c.fg(mint, "LIVE")
	if a.o.demo {
		mode = c.fg(purple, "DEMO")
	}
	if a.frozen != nil {
		mode = c.fg(amber, "PAUSED")
	}
	title := "[1] Overview"
	if a.page > 1 && a.page <= 9 {
		title = fmt.Sprintf("[%d] %s", a.page, titles[a.page])
	}
	if a.page == 0 {
		title = "[A] All servers"
	}
	if a.page == 10 {
		title = "[?] Shortcuts"
	}
	head := c.fg(badge, " PulseDash ") + "  " + c.fg(cyan, title)
	conn := c.fg(mint, "● "+n.name())
	if n.fault != "" {
		conn = c.fg(red, "× "+n.name())
	} else if n.host() == nil {
		conn = c.fg(amber, "○ "+n.name())
	}
	if w >= 92 {
		head += "   │   " + conn + "   │   " + n.transport()
	} else {
		head += "  " + conn
	}
	right := mode + "   " + stamp
	if w >= 114 {
		sec := 1
		if n.profile.SSH != "" && !a.o.demo {
			sec = 2
		}
		right = fmt.Sprintf("%s   %ds refresh   %s", mode, sec, stamp)
	}
	bar := c.fg(cyan, " [S]") + " Servers   "
	for i, v := range a.nodes {
		color, mark := mint, "● "
		if v.fault != "" {
			color, mark = red, "× "
		} else if v.host() == nil {
			color, mark = amber, "○ "
		}
		if i == a.selected {
			bar += c.fg(selected, " ▸ "+v.name()+" ")
		} else {
			bar += c.fg(color, mark) + v.name()
		}
		bar += "   "
	}
	count := n.alerts()
	health := c.fg(mint, "No alerts ")
	if count > 0 {
		txt := fmt.Sprintf("%d alerts ", count)
		if count == 1 {
			txt = "1 alert "
		}
		health = c.fg(red, txt)
	}
	if n.fault != "" {
		health = c.fg(red, "SSH offline ")
	}
	if width(bar)+width(health) > w {
		bar = fmt.Sprintf(" [S] Servers  %d/%d  ", a.selected+1, len(a.nodes)) + c.fg(selected, " ▸ "+n.name()+" ")
	}
	return []string{pair(head, right, w), pair(bar, health, w)}
}

func (a *app) footer(c paint, w int) string {
	if a.pending != nil {
		p := a.pending
		return c.fg(amber, fmt.Sprintf(" Y confirm / Esc cancel   %s %s on %s", p.Verb, p.Name, a.current().name()))
	}
	if a.status != "" && time.Now().Before(a.until) {
		return c.fg(amber, " "+a.status)
	}
	var s string
	switch a.page {
	case 1:
		s = " A Hosts   S Switch   Tab Focus   ↵ Inspect   P Pause   ? Help   Q Quit"
		if w >= 99 {
			s = " A All servers   S Servers   Tab Focus   ↵ Inspect   P Pause   I Incidents   ? Help   Q Quit"
		}
		if w < 77 {
			s = " A Hosts  S Hosts ↵ Open  P Pause  ? Help  Q Quit"
		}
		if a.frozen != nil {
			s = " P Resume    R Rewind    Esc Overview    Q Quit"
		}
	case 0:
		s = " ↑↓ Choose     ↵ View host     S Servers     Esc Back     Q Quit"
	case 9:
		s = " ↑↓ Select   ↵ Open   ← Parent   U Refresh   F SFTP   Esc Back   Q Quit"
	case 3:
		s = " N NetScope     ↑↓ Select interface    ↵ Pin    Esc Back    Q Quit"
	case 8:
		s = " / Search logs   I Incidents   R Rewind   G Map   Esc Back   Q Quit"
	case 5, 6:
		s = " ↑↓ Select    ↵ Inspect / monitor    Esc Back    Q Quit"
	case 4, 7:
		s = " ↑↓ Select    ↵ Inspect   Esc Back   Q Quit"
		if a.o.allow {
			s = " ↑↓ Select  ↵ Inspect   + Start   - Stop   X Restart   Esc Back  Q Quit"
		}
	case 10:
		s = " Esc Overview     Q Quit"
	default:
		s = " ↑↓ Select   ↵ Inspect    R Rewind   P Pause   Esc Back   Q Quit"
	}
	words := strings.Fields(s)
	for _, v := range words {
		if width(v) == 1 || v == "Esc" || v == "Tab" || v == "↑↓" {
			s = strings.Replace(s, " "+v+" ", " "+c.fg(mint, v)+" ", 1)
		}
	}
	return s
}
func (a *app) shell(c paint, w int) string {
	n := a.current()
	if n.demo && n.profile.SSH != "" {
		return c.fg(cyan, "[T] SSH") + "   demo@" + strings.ToLower(n.name()) + ":" + clean(n.filePath()) + "$ " + c.fg(mint, "█")
	}
	if n.profile.SSH != "" {
		if n.fault != "" {
			return c.fg(red, n.fault)
		}
		return c.fg(cyan, "[T] SSH") + "   " + n.name() + "   " + c.fg(cyan, "[F] SFTP") + "   " + c.fg(muted, "Open an interactive session")
	}
	return joined(c.fg(cyan, "[T] Shell")+"   "+clean(n.filePath())+" $ "+c.fg(mint, "█"), c.fg(muted, "Local device"), w)
}
func (a *app) overview(c paint, w, h int) []string {
	n := a.current()
	if w < 78 || h < 24 {
		return a.compact(c, w, h)
	}
	out := a.header(c, w)
	panel := func(id, pw, ph int, details string, body []string) []string {
		title := fmt.Sprintf("[%d] %s", id, titles[id])
		if details != "" {
			title += "   " + details
		}
		return c.box(pw, ph, title, body, a.focus == id)
	}
	// At 132 × 36 the main bands get 8, 11 and 9 rows. Shrink the
	// inter-panel gutters before sacrificing a whole feature on small screens.
	shell := 1
	if h >= 30 {
		shell = 3
	}
	gap := 0
	if h >= 33 {
		gap = 1
	}
	room := h - 3 - shell - 2*gap
	top := min(10, 6+max(0, (room-20)/3))
	mid := min(19, 9+max(0, (room-20)/3))
	low := room - top - mid
	if low > 14 {
		mid += low - 14
		low = 14
	}
	x := (w - 1) / 2
	y := w - 1 - x
	detail := n.extra.OS
	if width(detail) > x-22 {
		detail = fit(detail, x-22)
	}
	netName := n.net.Selected
	if netName == "" {
		netName = "auto"
	}
	out = append(out, columns(
		panel(2, x, top, detail, c.system(n, x-4, top-2)),
		panel(3, y, top, netName+" · last 60s", c.network(n, y-4, top-2, time.Minute)),
	)...)
	if gap > 0 {
		out = append(out, "")
	}
	left := (w - 2) / 3
	right := left
	center := w - 2 - left - right
	dh := mid / 2
	wh := mid - dh
	origin := ""
	if n.profile.SSH != "" && !n.demo {
		if len(n.profile.Checks.Targets) > 0 {
			origin = "client"
		}
		for _, r := range n.readings("web") {
			if r.Web != nil && r.Web.OnServer {
				if origin == "client" {
					origin = "mixed"
				} else if origin == "" {
					origin = "server"
				}
			}
		}
	}
	middle := append(panel(5, center, wh, origin, c.checks(n, "web", center-4)), panel(6, center, dh, "", c.checks(n, "db", center-4))...)
	out = append(out, columns(
		panel(4, left, mid, "", c.docker(n, left-4, mid-2)), middle,
		panel(7, right, mid, "", c.procs(n, right-4, mid-2)),
	)...)
	if gap > 0 {
		out = append(out, "")
	}
	x = w - 1 - right
	path := clean(n.filePath())
	if width(path) > right-18 {
		path = path[strings.LastIndexAny(path, "/\\")+1:]
		if width(path)+2 <= right-19 {
			path = "…/" + path
		}
		if width(path) > right-17 {
			path = ""
		}
	}
	out = append(out, columns(panel(8, x, low, "", c.logs(n, x-4, low-2)), panel(9, right, low, path, c.files(n, right-4)))...)
	if shell == 3 {
		out = append(out, c.box(w, 3, "", []string{a.shell(c, w-4)}, false)...)
	} else {
		out = append(out, " "+a.shell(c, w-1))
	}
	return append(out, a.footer(c, w))
}
func (a *app) compact(c paint, w, h int) []string {
	n := a.current()
	rows := a.header(c, w)
	row := func(key, value string) {
		if strings.HasPrefix(key, fmt.Sprintf("[%d]", a.focus)) {
			labelWidth := 15
			if c {
				labelWidth = 14
			}
			rows = append(rows, c.highlight(fit(key, labelWidth)+value, w))
		} else {
			rows = append(rows, c.fg(cyan, fit(" "+key, 16))+value)
		}
	}
	s := "Sampling…"
	if v := n.host(); v != nil {
		s = fmt.Sprintf("CPU %s   RAM %s   Disk %s", pct(v.CPU), pct(model.Percent(v.MemoryUsed, v.MemoryTotal)), pct(model.Percent(v.DiskUsed, v.DiskTotal)))
	} else if n.fault != "" {
		s = n.fault
	}
	row("[2] System", s)
	s = "Sampling…"
	if t := n.net.Current(); t != nil && t.Latest.Valid() {
		s = n.net.Selected + "   ↓ " + rate(t.Latest.Down()) + "   ↑ " + rate(t.Latest.Up())
	}
	row("[3] Network", s)
	dock := n.readings("docker")
	s = "Off · --docker"
	if n.profile.dockerEnabled() {
		s = "Detecting…"
	}
	if r, ok := n.tl.Latest().Find("docker"); ok {
		s = r.Detail
	}
	if len(dock) > 0 {
		s = fmt.Sprintf("%d containers", len(dock))
		for _, r := range dock {
			if r.State != model.OK {
				s += "  " + c.state(dockerStatus(r)) + " " + strings.TrimPrefix(r.Name, "docker/")
			}
		}
	}
	row("[4] Docker", s)
	for _, k := range []string{"web", "db"} {
		list := c.checks(n, k, w-17)
		name := "[5] Web / API"
		if k == "db" {
			name = "[6] Databases"
		}
		row(name, list[0])
		if h >= 22 && len(list) > 1 {
			row("", list[1])
		}
	}
	p := "No process data"
	if len(n.extra.Processes) > 0 {
		v := n.extra.Processes[0]
		p = v.Name + " " + pct(v.CPU)
	}
	if len(n.extra.Services) > 0 {
		v := n.extra.Services[0]
		p += "   " + v.Name + " " + c.state(v.State)
	}
	row("[7] Processes", p)
	row("[9] Files", clean(n.filePath()))
	row("[8] Logs", "")
	remaining := h - len(rows) - 2
	rows = append(rows, c.logs(n, w, remaining)...)
	for len(rows) < h-2 {
		rows = append(rows, "")
	}
	return append(rows, " "+a.shell(c, w-1), a.footer(c, w))
}
func (a *app) render(w, h int) []string {
	if w < 60 || h < 16 {
		return []string{fit("PulseDash · resize to 60×16 or larger · Q quit", w-1)}
	}
	w = min(240, w-1)
	h = min(100, h)
	c := paint(a.o.color)
	var rows []string
	switch {
	case a.check != nil:
		rows = a.checkScreen(c, w, h)
	case a.classic != nil:
		rows = a.classic.Render(a.current().tl, w, h-1)
		return append(rows, c.fg(cyan, " Esc  Return to PulseDash"))
	case a.network != nil:
		rows = a.network.Render(w, h-1)
		return append(rows, c.fg(cyan, " Esc  Return to PulseDash"))
	case a.page == 1:
		rows = a.overview(c, w, h)
	default:
		rows = a.details(c, w, h)
	}
	for i, r := range rows {
		if c {
			rows[i] = base + fit(r, w) + "\033[0m"
		} else {
			rows[i] = strings.TrimRight(fit(r, w), " ")
		}
	}
	return rows[:min(h, len(rows))]
}
func (a *app) detailRows(c paint, w, h int) ([]string, int) {
	n := a.current()
	var body []string
	start := 0
	switch a.page {
	case 0:
		body = append(body, c.fg(muted, fit("Host", w-46)+"Method      State      CPU    RAM   Disk  Alerts"))
		for _, v := range a.nodes {
			s := "Pending"
			var cpu, mem, disk string
			if r := v.host(); r != nil {
				cpu = pct(r.CPU)
				mem = pct(model.Percent(r.MemoryUsed, r.MemoryTotal))
				disk = pct(model.Percent(r.DiskUsed, r.DiskTotal))
				s = "Online"
			} else if v.fault != "" {
				s = "Offline"
			}
			method := v.transport()
			if v.profile.SSH != "" {
				method = "SSH"
				if v.profile.Platform != "" {
					method += " " + displayPlatform(v.profile.Platform)
				}
			}
			body = append(body, fit(v.name(), w-46)+fit(method, 12)+fit(c.state(s), 10)+fmt.Sprintf("%5s %6s %6s %5d", cpu, mem, disk, v.alerts()))
		}
		start = 1
	case 2:
		body = c.system(n, w, 7)
		body = append(body, "", c.fg(muted, "CPU history  ·  last minute"))
		if len(n.tl.Frames) > 0 {
			vals := make([]float64, w)
			for i := range vals {
				vals[i] = -1
			}
			for _, f := range n.tl.Frames {
				age := n.tl.Latest().At.Sub(f.At)
				col := w - 1 - int(age.Seconds()*float64(w)/60)
				if r, ok := f.Find("host"); ok && r.Host != nil && col >= 0 && col < w {
					vals[col] = max(vals[col], r.Host.CPU)
				}
			}
			body = append(body, c.bars(vals, cyan, max(1, min(8, h-10)))...)
		}
		return body, -1
	case 3:
		body = c.network(n, w, min(h-4, 9), time.Minute)
		if t := n.net.Current(); t != nil {
			stat := stream.Analyze(t.Window(nil, n.net.At, time.Minute))
			if stat.Count > 0 {
				body = append(body, "Peak ↓ "+netui.Speed(stat.PeakIn.Down())+"   ↑ "+netui.Speed(stat.PeakOut.Up())+"   Total "+netui.Bytes(stat.RX+stat.TX))
			}
		}
		body = append(body, "", c.fg(muted, "Interfaces   ·   N opens NetScope history"))
		start = len(body)
		for _, l := range n.net.Links {
			flag := ""
			if n.net.Selected == l.Name {
				flag = "  *"
			}
			rateText := "waiting"
			if t := n.net.Tracks[l.Name]; t != nil && t.Latest.Valid() {
				rateText = "↓ " + rate(t.Latest.Down()) + "   ↑ " + rate(t.Latest.Up())
			} else if !l.Up {
				rateText = "down"
			}
			body = append(body, pair(l.Name+flag, rateText, w))
		}
	case 4, 5, 6:
		kind := map[int]string{4: "docker", 5: "web", 6: "db"}[a.page]
		list := n.readings(kind)
		suggestions := n.suggested(kind)
		if len(list) == 0 && len(suggestions) == 0 {
			if a.page == 4 {
				return c.docker(n, w, h), -1
			}
			return c.checks(n, kind, w), -1
		}
		if a.page == 4 {
			body = append(body, c.fg(muted, dockerHeader(w)))
			start = 1
		}
		if a.page == 5 || a.page == 6 {
			caption := "Configured checks"
			if a.page == 5 {
				caption = "Profile URLs run here"
			}
			if len(suggestions) > 0 {
				caption += " · Enter to verify a suggestion on this host"
			}
			body = append(body, c.fg(muted, caption))
			start = 1
		}
		for _, r := range list {
			if a.page == 4 {
				body = append(body, c.dockerRow(r, w))
				continue
			}
			side := w / 2
			body = append(body, c.checkRow(r, side, n.demo)+"   "+c.fg(muted, r.Detail))
		}
		for _, suggestion := range suggestions {
			body = append(body, suggestion.detail(c, w))
		}
	case 7:
		if len(n.extra.Processes) == 0 {
			body = append(body, c.fg(muted, "No process access · check OS permissions"))
		} else {
			header := "   PID " + fit("Process or service", w-19) + "  CPU    RAM"
			if c {
				header = " " + header
			}
			body = append(body, c.fg(muted, " "+header))
		}
		start = len(body)
		for _, v := range n.extra.Services {
			body = append(body, pair("     — "+v.Name, c.state(v.State), w))
		}
		for _, p := range n.extra.Processes {
			body = append(body, procRow(p, w))
		}
	case 8:
		if len(n.tl.Events) == 0 {
			return c.logs(n, w, h), -1
		}
		body = c.logs(n, w, len(n.tl.Events))
	case 9:
		if n.files.Problem != "" {
			return []string{n.files.Problem}, -1
		}
		caption := "Name"
		if n.files.More {
			caption += " (first 256 entries)"
		}
		body = append(body, c.fg(muted, pair(caption, "Size   Mode      ", w)))
		start = 1
		for _, e := range n.files.Entries {
			body = append(body, c.fileRow(e, true, w))
		}
		if len(n.files.Entries) == 0 {
			return append(body, "Empty directory"), -1
		}
	case 10:
		return []string{
			c.fg(cyan, "Dashboard"),
			"1 Overview   2 System    3 Network    4 Docker",
			"5 Web / API  6 Database  7 Processes  8 Logs   9 Files",
			"Tab / ↑↓     Focus a panel or move the selection",
			"Enter        Expand or inspect     Esc  Back",
			"A All hosts  S Servers    P / Space Pause   Q Quit",
			"T Shell / SSH    F SFTP    U Refresh directory",
			"I Incidents     R Rewind    G Map    / Log search",
			"N NetScope      [ ] Range in NetScope    P Peak",
			"Actions (+ start, - stop, X restart) need --allow-actions",
			"and confirmation. No actions run in demo mode.",
			"Network and incident tools have their own keys. Esc returns.",
		}, -1
	}
	return body, start
}
func (a *app) details(c paint, w, h int) []string {
	rows := a.header(c, w)
	name := "Keyboard shortcuts"
	if a.page < 10 {
		name = titles[a.page]
	}
	if a.page == 9 {
		name += "   " + clean(a.current().filePath())
	}
	if a.page == 4 {
		for _, r := range a.current().readings("docker") {
			if r.Container != nil && r.Container.Engine != "" {
				name += "   " + r.Container.Engine + "  ·  host → container"
				break
			}
		}
	}
	size := h - 5
	body, start := a.detailRows(c, w-6, size)
	if start >= 0 && start < size && len(body) > start {
		a.row = max(0, min(len(body)-start-1, a.row))
		pos := a.row + start
		for i := start; i < len(body); i++ {
			if i == pos {
				body[i] = c.highlight(body[i], w-4)
			} else if c {
				body[i] = "  " + body[i]
			} else {
				body[i] = " " + body[i]
			}
		}
		if len(body) > size {
			lo := max(start, min(len(body)-size+start, pos-(size-start)/2))
			body = append(body[:start], body[lo:lo+size-start]...)
		}
	}
	rows = append(rows, c.box(w, h-3, name, body, false)...)
	return append(rows, a.footer(c, w))
}
