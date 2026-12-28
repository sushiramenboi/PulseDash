package dashboard

import (
	"fmt"
	"pulsedash/internal/model"
	"pulsedash/internal/netprobe/stream"
	"strings"
	"time"
)

var titles = []string{"All servers", "Overview", "System", "Network", "Docker", "Websites & APIs", "Databases", "Processes & services", "Logs & alerts", "Files"}

func (c paint) system(n *node, w, h int) []string {
	v := n.host()
	if v == nil {
		why := n.fault
		if why == "" {
			why = "Waiting for host counters…"
		}
		return []string{c.fg(amber, why)}
	}
	x := n.extra
	total := func(used, capacity uint64) string {
		if capacity == 0 {
			return "—"
		}
		return humanBytes(used) + " / " + humanBytes(capacity)
	}
	var out []string
	cores := ""
	if x.Cores > 0 {
		cores = fmt.Sprintf("%d cores", x.Cores)
	}
	for _, row := range []struct {
		key   string
		value float64
		label string
	}{
		{"CPU", v.CPU, cores}, {"RAM", model.Percent(v.MemoryUsed, v.MemoryTotal), total(v.MemoryUsed, v.MemoryTotal)}, {"Disk", model.Percent(v.DiskUsed, v.DiskTotal), total(v.DiskUsed, v.DiskTotal)},
	} {
		bar := min(45, w-26)
		out = append(out, pair(fit(row.key, 5)+c.meter(row.value, bar)+fmt.Sprintf(" %4s", pct(row.value)), row.label, w))
	}
	if h >= 5 {
		out = append(out, "")
	}
	meta := "Uptime " + readableDuration(v.Uptime)
	if x.Temp != "" {
		meta = "Temp " + x.Temp + "   " + meta
	}
	if x.Load != "" {
		meta = joined(meta, "Load "+x.Load, w)
	}
	out = append(out, meta)
	if h >= 7 {
		out = append(out, "")
	}
	if h >= 6 {
		out = append(out, c.fg(muted, ioLine(v)))
	}
	return out
}
func ioLine(h *model.Host) string {
	if h.Read < 0 || h.Write < 0 {
		return "Disk I/O unavailable"
	}
	return fmt.Sprintf("Disk I/O   Read %s/s    Write %s/s", humanBytes(uint64(h.Read)), humanBytes(uint64(h.Write)))
}
func (c paint) network(n *node, w, h int, span time.Duration) []string {
	track := n.net.Current()
	if track == nil || n.fault != "" {
		return []string{c.fg(muted, "Waiting for an interface…")}
	}
	if !track.Latest.Valid() {
		return []string{c.fg(muted, clean(track.Latest.Missing))}
	}
	var out []string
	pts := track.Window(nil, n.net.At, span)
	levels := min(6, max(1, (h-1)/2))
	for i, dir := range []string{"↓ RX", "↑ TX"} {
		col := cyan
		speed := track.Latest.Down()
		if i == 1 {
			col = purple
			speed = track.Latest.Up()
		}
		label := c.fg(col, dir) + " " + rate(speed)
		if h == 4 && i == 1 {
			out = append(out, "")
		}
		vals := stream.Plot(pts, n.net.At, span, max(1, w-17), i == 1)
		for j, s := range c.bars(vals, col, levels) {
			lhs := ""
			if j == levels/2 {
				lhs = label
			}
			out = append(out, fit(lhs, 17)+s)
		}
	}
	meta := ""
	if n.extra.Connections >= 0 {
		meta = fmt.Sprintf("%d TCP", n.extra.Connections)
	}
	if n.link.Loss != "" {
		meta += "   " + n.link.Loss + " loss"
	} else {
		meta += fmt.Sprintf("   %d link errors", stream.Analyze(pts).Errors)
	}
	if n.link.RTT != "" {
		meta += "   " + n.link.RTT + " RTT"
	}
	out = append(out, strings.TrimSpace(meta))
	return out
}
func dockerStatus(r model.Reading) string {
	if r.State == model.OK {
		return "Up"
	}
	if r.State == model.Unknown {
		if r.Container != nil && r.Container.Running {
			return "Up"
		}
		return "Unknown"
	}
	if r.State == model.Slow {
		return "Busy"
	}
	switch strings.ToLower(r.Detail) {
	case "exited":
		return "Exited"
	case "paused":
		return "Paused"
	case "health check failed":
		return "Unhealthy"
	case "restarting":
		return "Restart"
	case "expected container missing":
		return "Missing"
	}
	return "Stopped"
}
func dockerHeader(w int) string {
	if w >= 50 {
		return fit("Container", w-22-portWidth(w)) + fit("Ports", portWidth(w)) + "  CPU   RAM  State"
	}
	if w >= 29 {
		return fit("Container", w-22) + "  CPU   RAM  State"
	}
	return pair("Container", "State", w)
}
func portWidth(w int) int { return min(52, max(15, w/3)) }
func (c paint) dockerRow(r model.Reading, w int) string {
	name := strings.TrimPrefix(r.Name, "docker/")
	st := dockerStatus(r)
	cpu, mem := "—", "—"
	if r.Container != nil {
		cpu = pct(r.Container.CPU)
		mem = fmtMemory(r.Container.Memory)
	}
	if w >= 50 {
		ports := ""
		if r.Container != nil {
			ports = r.Container.PortSummary()
		}
		if ports == "" {
			ports = "—"
		}
		name = fit(name, w-22-portWidth(w)) + fit(ports, portWidth(w)-1) + " "
	}
	var text string
	if w >= 29 {
		text = fit(name, w-22) + fmt.Sprintf("%5s %5s  ", cpu, mem) + fit(st, 9)
	} else {
		text = pair(name, st, w)
	}
	if r.State == model.Down {
		return c.fg(tint, fit(text, w))
	}
	if w >= 29 {
		return fit(name, w-22) + fmt.Sprintf("%5s %5s  ", cpu, mem) + c.state(st)
	}
	return pair(name, c.state(st), w)
}
func (c paint) docker(n *node, w, h int) []string {
	rows := n.readings("docker")
	if len(rows) == 0 {
		if r, ok := n.tl.Latest().Find("docker"); ok {
			return []string{c.fg(muted, r.Detail)}
		}
		if n.fault != "" && n.profile.dockerEnabled() {
			return []string{c.fg(muted, "SSH unavailable")}
		}
		if n.profile.dockerEnabled() {
			return []string{c.fg(muted, "Waiting for Docker…")}
		}
		if n.profile.SSH != "" {
			return []string{c.fg(muted, "Not enabled"), c.fg(cyan, "Set docker in fleet")}
		}
		return []string{c.fg(muted, "Not enabled"), c.fg(cyan, "./pulse --docker")}
	}
	hdr := dockerHeader(w)
	out := []string{c.fg(muted, hdr)}
	running, stopped := 0, 0
	for _, r := range rows {
		if r.State == model.Down && r.Detail != "Health check failed" {
			stopped++
		} else if r.Container != nil {
			running++
		}
	}
	limit := h - 1
	if h >= 6 {
		limit--
	}
	if len(rows) > limit {
		var ordered []model.Reading
		for _, r := range rows {
			if r.State != model.OK {
				ordered = append(ordered, r)
			}
		}
		for _, r := range rows {
			if r.State == model.OK {
				ordered = append(ordered, r)
			}
		}
		rows = ordered
	}
	for _, r := range rows[:min(limit, len(rows))] {
		out = append(out, c.dockerRow(r, w))
	}
	if len(out)+1 < h {
		out = append(out, c.fg(edge, line(w)))
	}
	out = append(out, fmt.Sprintf("%d running   %d stopped", running, stopped))
	return out
}
func (c paint) checkRow(r model.Reading, w int, demo bool) string {
	name := r.Name
	suffix := c.state(strings.ToUpper(r.State))
	if r.Web != nil && r.Web.Status > 0 {
		code := fmt.Sprint(r.Web.Status)
		if r.State == model.OK {
			suffix = c.fg(mint, code)
		} else {
			if w >= 34 {
				suffix += " " + code
			} else if r.State == model.Slow {
				suffix = c.fg(amber, "SLOW")
			} else {
				suffix = c.fg(amber, code)
				if r.State == model.Down {
					suffix = c.fg(red, code)
				}
			}
		}
	}
	if demo && r.Web != nil && name == "api" {
		name = "/api/health"
	}
	if r.DB != nil {
		if name == "postgres" {
			name = "PostgreSQL"
		} else if name == "mysql" {
			name = "MySQL"
		}
		if r.DB.Authenticated && r.State == model.OK {
			suffix = c.fg(mint, fmt.Sprintf("%d conns", r.DB.Sessions))
			if w < 26 {
				suffix = c.fg(mint, fmt.Sprintf("%d con", r.DB.Sessions))
			}
		}
	}
	if r.Latency >= 0 && (r.Web != nil || r.DB != nil) {
		if w < 26 {
			suffix += fmt.Sprintf(" %.0fms", r.Latency)
		} else {
			suffix += fmt.Sprintf(" %4.0f ms", r.Latency)
		}
	}
	return pair(name, suffix, w)
}
func (c paint) checks(n *node, kind string, w int) []string {
	var out []string
	for _, r := range n.readings(kind) {
		out = append(out, c.checkRow(r, w, n.demo))
	}
	for _, item := range n.suggested(kind) {
		out = append(out, item.summary(c, w))
	}
	if len(out) > 0 {
		return out
	}
	if n.profile.servicesEnabled() && !n.demo {
		if kind == "web" && len(n.profile.Checks.Targets) > 0 || kind == "db" && len(n.profile.Checks.Databases) > 0 {
			return []string{c.fg(muted, "Checking…")}
		}
		if n.inventory.Listeners == nil && n.inventory.ListenerIssue == "" && n.fault == "" {
			return []string{c.fg(muted, "Detecting services…")}
		}
		return []string{c.fg(muted, n.inventoryMessage())}
	}
	if kind == "web" {
		if len(n.profile.Checks.Targets) > 0 {
			return []string{c.fg(muted, "Probing…")}
		}
		if n.profile.SSH != "" {
			return []string{c.fg(muted, "No targets"), c.fg(cyan, "Set targets in fleet")}
		}
		return []string{c.fg(muted, "No targets"), c.fg(cyan, "./pulse dashboard URL")}
	}
	if len(n.profile.Checks.Databases) > 0 {
		return []string{c.fg(muted, "Waiting for checks…")}
	}
	if n.profile.SSH != "" {
		return []string{c.fg(muted, "No database checks"), c.fg(cyan, "Set databases in fleet")}
	}
	return []string{c.fg(muted, "No checks configured"), c.fg(cyan, "--postgres  --mysql")}
}
func procRow(p process, w int) string {
	if w < 29 {
		return pair(p.Name, pct(p.CPU)+" "+humanBytes(p.Memory), w)
	}
	return fmt.Sprintf("%6d ", p.PID) + fit(p.Name, w-19) + fmt.Sprintf("%5s %6s", pct(p.CPU), humanBytes(p.Memory))
}
func procHeader(w int) string {
	if w < 29 {
		return pair("Process", "CPU  RAM", w)
	}
	return "   PID " + fit("Process", w-19) + "  CPU    RAM"
}
func (c paint) procs(n *node, w, h int) []string {
	x := n.extra
	var rows []string
	if len(x.Processes) > 0 {
		rows = append(rows, c.fg(muted, procHeader(w)))
		count := max(1, h-2-min(2, len(x.Services)))
		for _, p := range x.Processes[:min(count, len(x.Processes))] {
			rows = append(rows, procRow(p, w))
		}
	} else {
		rows = append(rows, c.fg(muted, "No process access"))
	}
	if len(x.Services) > 0 {
		rows = append(rows, c.fg(edge, line(w)))
		for _, s := range x.Services {
			rows = append(rows, pair(s.Name, c.state("● "+s.State), w))
		}
	} else {
		rows = append(rows, c.fg(muted, "No service data"))
	}
	return rows
}
func (c paint) eventLine(v model.Event, w int) string {
	col := mint
	if v.Level == model.Error {
		col = red
	} else if v.Level == model.Warn {
		col = amber
	}
	message := v.Message
	if col != mint {
		message = c.fg(col, message)
	}
	if w < 57 {
		level := map[string]string{model.Error: "ERR", model.Info: "INF", model.Warn: "WRN"}[v.Level]
		return c.fg(muted, v.At.Format("15:04:05")) + " " + c.fg(col, level) + " " + fit(v.Source, 8) + " " + message
	}
	src := min(18, max(8, w/5))
	return c.fg(muted, v.At.Format("15:04:05")) + "  " + c.fg(col, fit(strings.ToUpper(v.Level), 6)) + fit(v.Source, src) + " " + message
}
func (c paint) logs(n *node, w, h int) []string {
	var rows []string
	for i := len(n.tl.Events) - 1; i >= 0 && len(rows) < h; i-- {
		rows = append(rows, c.eventLine(n.tl.Events[i], w))
	}
	if len(rows) == 0 {
		return []string{c.fg(muted, "No events in the last minute")}
	}
	return rows
}
func (c paint) fileRow(e entry, detail bool, w int) string {
	name := clean(e.Name)
	if e.Link {
		name = c.fg(purple, name+" @")
	} else if e.Directory {
		name = c.fg(cyan, name+"/")
	}
	if detail {
		return pair(name, fmt.Sprintf("%8s   %s", humanBytes(uint64(max(0, e.Size))), e.Mode), w)
	}
	return name
}
func (c paint) files(n *node, w int) []string {
	if n.files.Problem != "" {
		return []string{c.fg(muted, n.files.Problem)}
	}
	var rows []string
	for _, e := range n.files.Entries {
		rows = append(rows, c.fileRow(e, false, w))
	}
	if len(rows) == 0 {
		rows = []string{"Empty directory"}
	}
	return rows
}
