package dashboard

import (
	"fmt"
	"math"
	"pulsedash/internal/tui"
	"slices"
	"strings"
)

const (
	ink      = "38;2;224;234;247"
	muted    = "38;2;154;179;204"
	edge     = "38;2;105;147;175"
	mint     = "1;38;2;110;235;159"
	cyan     = "1;38;2;100;225;240"
	purple   = "38;2;191;154;253"
	amber    = "38;2;251;195;103"
	red      = "1;38;2;255;119;117"
	selected = "1;38;2;7;23;35;48;2;123;240;165"
	badge    = "1;38;2;7;23;35;48;2;101;224;240"
	tint     = "1;38;2;255;153;148;48;2;67;35;48"
	base     = "\033[0;48;2;11;18;29;" + ink + "m"
)

type paint bool

func (c paint) fg(code, s string) string {
	if !c || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + base
}
func (c paint) state(st string) string {
	switch strings.TrimPrefix(strings.ToLower(st), "● ") {
	case "running", "active", "ok", "up", "online", "info", "healthy", "200":
		return c.fg(mint, st)
	case "down", "error", "exited", "failed", "stopped", "unhealthy", "offline":
		return c.fg(red, st)
	case "unknown", "loading", "pending":
		return c.fg(muted, st)
	}
	return c.fg(amber, st)
}
func fit(s string, n int) string { return tui.Fit(s, n) }
func width(s string) int         { return tui.Width(s) }
func pair(left, right string, n int) string {
	rw := width(right)
	if n-rw < 1 {
		return fit(left, n)
	}
	return fit(left, n-rw) + right
}
func line(width int) string { return strings.Repeat("─", max(0, width)) }
func (c paint) box(w, h int, title string, body []string, focused bool) []string {
	if h <= 0 {
		return nil
	}
	if h == 1 {
		return []string{fit(c.fg(cyan, title), w)}
	}
	if w < 31 {
		title = strings.Replace(title, "Processes & services", "Processes + svc", 1)
		title = strings.Replace(title, "Websites & APIs", "Web & APIs", 1)
	}
	title = strings.TrimRight(fit(title, w-5), " ")
	out := []string{c.fg(edge, "╭─ ") + c.fg(cyan, title) + c.fg(edge, " "+line(w-width(title)-5)+"╮")}
	if title == "" {
		out[0] = c.fg(edge, "╭"+line(w-2)+"╮")
	}
	side := c.fg(edge, "│")
	bottom := c.fg(edge, "╰"+line(w-2)+"╯")
	if focused {
		// A double outline keeps keyboard focus visible in monochrome.
		side = c.fg(cyan, "║")
		bottom = c.fg(cyan, "╚"+strings.Repeat("═", w-2)+"╝")
		if c {
			out[0] = c.fg(cyan, "╔") + c.highlight(title, w-2) + c.fg(cyan, "╗")
		} else {
			out[0] = "╔═ " + title + " " + strings.Repeat("═", w-width(title)-5) + "╗"
		}
	}
	for i := 0; i < h-2; i++ {
		s := ""
		if i < len(body) {
			s = body[i]
		}
		out = append(out, side+" "+fit(s, w-4)+" "+side)
	}
	return append(out, bottom)
}
func columns(groups ...[]string) []string {
	out := make([]string, len(groups[0]))
	for j, g := range groups {
		for i, s := range g {
			if j > 0 {
				out[i] += " "
			}
			out[i] += s
		}
	}
	return out
}
func pct(f float64) string {
	if f < 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", f)
}
func humanBytes(v uint64) string {
	if v == 0 {
		return "0B"
	}
	x := float64(v)
	for _, u := range []string{"B", "K", "M", "G", "T", "P", "E"} {
		if x < 1024 {
			if x >= 10 || x == math.Trunc(x) {
				return fmt.Sprintf("%.0f%s", x, u)
			}
			return fmt.Sprintf("%.1f%s", x, u)
		}
		x /= 1024
	}
	return "—"
}
func fmtMemory(v uint64) string {
	if v == 0 {
		return "—"
	}
	return humanBytes(v)
}
func rate(val float64) string {
	if val < 0 {
		return "—"
	}
	if val >= 1000 {
		return fmt.Sprintf("%.1f Gbps", val/1000)
	}
	if val >= 1 {
		return fmt.Sprintf("%.1f Mbps", val)
	}
	return fmt.Sprintf("%.1f Kbps", val*1000)
}
func (c paint) meter(v float64, w int) string {
	if w <= 0 {
		return ""
	}
	k := max(0, min(w, int(math.Round(float64(w)*v/100))))
	col := mint
	if v >= 85 {
		col = amber
	}
	if v >= 95 {
		col = red
	}
	return c.fg(col, strings.Repeat("▉", k)) + c.fg("38;2;52;70;90", strings.Repeat("░", w-k))
}
func (c paint) bars(vals []float64, col string, h int) []string {
	const blocks = " ▁▂▃▄▅▆▇█"
	high := math.Max(0.00001, slices.Max(vals))
	out := make([]string, h)
	for j := range out {
		var b strings.Builder
		for _, v := range vals {
			if v < 0 {
				if j == h-1 {
					b.WriteRune('·')
				} else {
					b.WriteByte(' ')
				}
				continue
			}
			level := max(1, int(math.Round(v/high*float64(h*8))))
			b.WriteRune([]rune(blocks)[min(8, max(0, level-(h-1-j)*8))])
		}
		out[j] = c.fg(col, b.String())
	}
	return out
}
func joined(left, right string, w int) string {
	if width(left)+width(right)+1 > w {
		return left
	}
	return pair(left, right, w)
}
func (c paint) highlight(s string, w int) string {
	row := tui.Highlight(s, w, bool(c))
	if c {
		row += base
	}
	return row
}
