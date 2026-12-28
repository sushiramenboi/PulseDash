package netcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
	"pulsedash/internal/netprobe/ui"
)

type reading struct {
	Interface string   `json:"interface"`
	State     string   `json:"state"`
	Down      *float64 `json:"download_mbps"`
	Up        *float64 `json:"upload_mbps"`
	Reason    string   `json:"reason,omitempty"`
}

func row(m *stream.Monitor, l source.Link) reading {
	r := reading{Interface: l.Name, State: ui.LinkState(l)}
	t := m.Tracks[l.Name]
	if t == nil {
		r.Reason = "Outside track limit"
		return r
	}
	p := t.Latest
	if !p.Valid() {
		if p.Missing == "Interface missing" || p.Missing == "Collector unavailable" {
			r.State = "unknown"
		}
		r.Reason = p.Missing
		return r
	}
	down, up := p.Down(), p.Up()
	r.Down = &down
	r.Up = &up
	return r
}
func writeJSON(w io.Writer, cmd string, info source.Info, m *stream.Monitor, window time.Duration) error {
	out := map[string]any{
		"version": version, "at": m.At.UTC().Format(time.RFC3339Nano),
		"scope": "local-interface", "simulated": info.Simulated, "source": info.Name,
		"sample_interval_ms": m.Period.Milliseconds(), "dropped_frames": m.Missed,
		"out_of_order": m.OutOfOrder, "omitted_interfaces": m.Omitted,
		"current": nil, "totals": nil, "window_seconds": window.Seconds(),
	}
	if info.Simulated {
		out["scope"] = "simulated-interface"
	}
	if m.LastErr != nil {
		out["error"] = m.LastErr.Error()
	}
	if t := m.Current(); t != nil {
		out["current"] = row(m, t.Link)
		s := stream.Analyze(t.Window(nil, m.At, window))
		out["missing_samples"] = s.Gaps
		out["observed_seconds"] = s.Covered.Seconds()
		if s.Count > 0 {
			out["totals"] = map[string]any{
				"rx_bytes": s.RX, "tx_bytes": s.TX, "interface_errors": s.Errors,
				"average_download_mbps": s.AvgDown(), "average_upload_mbps": s.AvgUp(),
				"peak_download_mbps": s.PeakIn.Down(), "peak_upload_mbps": s.PeakOut.Up(),
				"rate_changes": s.Alerts,
			}
		}
	}
	switch cmd {
	case "interfaces":
		links := make([]reading, 0, len(m.Links))
		for _, l := range m.Links {
			links = append(links, row(m, l))
		}
		out["interfaces"] = links
	case "doctor":
		out["capabilities"] = ui.Capabilities(info, m)
	}
	return json.NewEncoder(w).Encode(out)
}

func writeText(cmd string, info source.Info, m *stream.Monitor, window time.Duration) {
	t := m.Current()
	scope := "LOCAL DEVICE"
	if info.Simulated {
		scope = "DEMO / SIMULATED"
	}
	if cmd == "bandwidth" {
		if t == nil || !t.Latest.Valid() {
			why := "No interface"
			if t != nil {
				why = t.Latest.Missing
			}
			fmt.Printf("%s  %s  %s  —  %s\n", m.At.Format("15:04:05"), scope, m.Selected, why)
			return
		}
		fmt.Printf("%s  %s  %s  ↓ %s  ↑ %s\n", m.At.Format("15:04:05"), scope, m.Selected, ui.Speed(t.Latest.Down()), ui.Speed(t.Latest.Up()))
		return
	}
	fmt.Printf("NETSCOPE    %s    %s\n", scope, info.Name)
	switch cmd {
	case "doctor":
		fmt.Printf("Selected interface   %s\n", m.Selected)
		for _, x := range ui.Capabilities(info, m) {
			fmt.Printf("%-20s %-13s %s\n", x.Feature, x.State, x.Detail)
		}
	case "interfaces":
		fmt.Printf("%-20s %-12s %14s %14s\n", "INTERFACE", "STATE", "DOWNLOAD", "UPLOAD")
		for _, l := range m.Links {
			down, up := "—", "—"
			r := row(m, l)
			if r.Down != nil {
				down = ui.Speed(*r.Down)
				up = ui.Speed(*r.Up)
			}
			fmt.Printf("%-20s %-12s %14s %14s  %s\n", l.Name, r.State, down, up, r.Reason)
		}
	default:
		if t == nil {
			fmt.Println("No active interface.")
			return
		}
		if !t.Latest.Valid() {
			fmt.Println(m.Selected, "—", t.Latest.Missing)
		}
		s := stream.Analyze(t.Window(nil, m.At, window))
		if s.Count == 0 {
			fmt.Println("No complete measurements.")
			return
		}
		fmt.Println(ui.Summary(s, m.Selected))
		fmt.Printf("Download    average %s   peak %s at %s\n", ui.Speed(s.AvgDown()), ui.Speed(s.PeakIn.Down()), s.PeakIn.At.Format("15:04:05"))
		fmt.Printf("Upload      average %s   peak %s at %s\n", ui.Speed(s.AvgUp()), ui.Speed(s.PeakOut.Up()), s.PeakOut.At.Format("15:04:05"))
		fmt.Printf("Rate changes %d   Missing samples %d   Queue drops %d\n", s.Alerts, s.Gaps, m.Missed)
	}
}
