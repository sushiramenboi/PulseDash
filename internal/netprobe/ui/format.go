package ui

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
)

func Speed(mbit float64) string {
	switch {
	case mbit >= 1000:
		return fmt.Sprintf("%.2f Gb/s", mbit/1000)
	case mbit >= 1:
		return fmt.Sprintf("%.2f Mb/s", mbit)
	case mbit >= 0.001:
		return fmt.Sprintf("%.1f kb/s", mbit*1000)
	default:
		return fmt.Sprintf("%.0f b/s", mbit*1e6)
	}
}
func Bytes(v uint64) string {
	x := float64(v)
	for _, u := range []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"} {
		if x < 1000 {
			if u == "B" {
				return fmt.Sprintf("%.0f B", x)
			}
			return fmt.Sprintf("%.2f %s", x, u)
		}
		x /= 1000
	}
	return fmt.Sprintf("%d B", v)
}
func Duration(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	d = d.Round(100 * time.Millisecond)
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}
func Summary(s stream.Stats, name string) string {
	if s.Count == 0 {
		return "Waiting for a complete interval on " + name + "."
	}
	return fmt.Sprintf("%s received %s and sent %s in %s of readings.", name, Bytes(s.RX), Bytes(s.TX), Duration(s.Covered))
}
func Describe(p stream.Point) string {
	switch {
	case p.Missing != "":
		return p.Missing
	case p.Alert != "":
		value := p.Down()
		if p.Alert == "Upload rise" {
			value = p.Up()
		}
		return fmt.Sprintf("%s  %s vs %s recent average", p.Alert, Speed(value), Speed(p.Baseline))
	case p.Errors > 0:
		return fmt.Sprintf("%d interface errors in %s", p.Errors, Duration(p.Span))
	default:
		return fmt.Sprintf("%s in and %s out over %s", Bytes(p.RX), Bytes(p.TX), Duration(p.Span))
	}
}

type Capability struct {
	Feature string `json:"feature"`
	State   string `json:"state"`
	Detail  string `json:"detail"`
}

func Capabilities(info source.Info, m *stream.Monitor) []Capability {
	signal := "Ready"
	detail := info.Name
	if info.Simulated {
		signal = "Demo"
	}
	if m.LastErr != nil || m.Current() == nil {
		signal = "Unavailable"
		detail = "No readable link. Select an active interface with --interface."
	} else if !m.Current().Latest.Valid() {
		signal = "Waiting"
		detail = m.Current().Latest.Missing
	}
	apps := Capability{"Per-app usage", "Unavailable", "Requires macOS nettop in this build."}
	if runtime.GOOS == "darwin" {
		apps = Capability{"Per-app usage", "Opt-in", "Try netscope apps. macOS may limit visibility."}
	}
	if info.Simulated {
		apps = Capability{"Per-app usage", "Demo", "netscope apps --demo shows example data."}
	}
	return []Capability{
		{"Local counters", signal, detail},
		{"Network Rewind", "Ready", "15 min in memory only while this process runs."},
		{"Rate changes", "Local", "Needs 30s of valid readings to compare."},
		apps,
		{"Device totals", "Unavailable", "Needs a gateway flow source or enrolled agents."},
		{"DNS requests", "Unavailable", "Needs a supported, authorized resolver log."},
		{"Internet latency", "Off", "No active probes. Traffic alone cannot explain lag."},
	}
}
func LinkState(v source.Link) string {
	if !v.Up {
		return "down"
	}
	if v.Loopback {
		return "loopback"
	}
	if v.Primary {
		return "default"
	}
	return "up"
}

func Graph(bars []float64, rows int) []string {
	maxV := 0.0
	for _, b := range bars {
		maxV = max(maxV, b)
	}
	shades := []rune(" ▁▂▃▄▅▆▇█")
	result := make([]string, rows)
	for r := 0; r < rows; r++ {
		var line strings.Builder
		for _, b := range bars {
			if b < 0 {
				if r == rows-1 {
					line.WriteRune('·')
				} else {
					line.WriteByte(' ')
				}
				continue
			}
			units := 0
			if maxV > 0 && b > 0 {
				units = max(1, int(math.Round(b/maxV*float64(rows*8))))
			}
			if b == 0 && r == rows-1 {
				line.WriteRune('─')
				continue
			}
			line.WriteRune(shades[min(8, max(0, units-(rows-1-r)*8))])
		}
		result[r] = line.String()
	}
	return result
}
