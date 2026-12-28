package classic

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/history"
	"pulsedash/internal/model"
)

func autoName(raw string, existing []config.Target) string {
	base := "web"
	if u, err := url.Parse(raw); err == nil {
		host := strings.ToLower(strings.ReplaceAll(u.Hostname(), ":", "-"))
		host = strings.Trim(host, "-.")
		if len(host) > 40 {
			host = host[:40]
		}
		if host != "host" && host != "docker" && host != "" && config.ValidFilter(host) {
			base = host
		}
	}
	taken := map[string]bool{}
	for _, v := range existing {
		taken[v.Name] = true
	}
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	return name
}
func (o options) mode() string {
	if o.ui.Lab {
		return "lab"
	}
	if o.ui.Demo {
		return "demo"
	}
	return "live"
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "pulsecli:", err)
	return 2
}

// Machine-readable reports contain structured observations and service
// paths. Application log contents are excluded even when the log is evidence.
type diagnosis struct {
	Source    string     `json:"source"`
	Symptom   string     `json:"symptom"`
	At        time.Time  `json:"observed_at"`
	Recovered *time.Time `json:"recovered_at,omitempty"`
	Inspect   []string   `json:"inspect_path,omitempty"`
	Signals   int        `json:"related_signals"`
}

func diagnose(t model.Timeline) []diagnosis {
	var out []diagnosis
	for _, i := range t.Grouped().Incidents {
		d := diagnosis{Source: i.Source, Symptom: i.Symptom, At: i.At, Signals: len(i.Evidence)}
		if !i.Recovered.IsZero() {
			d.Recovered = &i.Recovered
		}
		if paths := t.Rank(i); len(paths) > 0 {
			d.Inspect = paths[0].Path
		}
		out = append(out, d)
	}
	return out
}

func listHistory(o options) int {
	windows, err := history.List(o.file)
	if err != nil {
		return fail(err)
	}
	if o.json {
		if err := json.NewEncoder(os.Stdout).Encode(windows); err != nil {
			return fail(err)
		}
		return 0
	}
	fmt.Println("ID      WINDOW END           MODE    FRAMES   INCIDENTS   LATEST SOURCE")
	for _, w := range windows {
		fmt.Printf("%-7d %-20s %-7s %-8d %-11d %s\n", w.ID, w.At.Local().Format("2006-01-02 15:04:05"), w.Mode, w.Frames, w.Incidents, w.Latest)
	}
	fmt.Println("Windows overlap. Use replay FILE --id N to inspect one.")
	return 0
}

func showReport(o options) int {
	r, err := history.ReportFile(o.file)
	if err != nil {
		return fail(err)
	}
	if o.json {
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			return fail(err)
		}
		return 0
	}
	fmt.Printf("PULSECLI    %s recording    %s to %s\n", strings.ToUpper(r.Mode), r.From.Local().Format(time.DateTime), r.To.Local().Format(time.DateTime))
	fmt.Printf("%-22s %7s %6s %6s %6s %10s %8s %10s %8s\n", "SOURCE", "CHECKS", "OK", "SLOW", "DOWN", "RESTRICTED", "UNKNOWN", "MEAN MS", "SPIKES")
	for _, s := range r.Services {
		ms := "—"
		if s.AverageMS != nil {
			ms = fmt.Sprintf("%.2f", *s.AverageMS)
		}
		fmt.Printf("%-22s %7d %6d %6d %6d %10d %8d %10s %8d\n", s.Name, s.Checks, s.OK, s.Slow, s.Down, s.Restricted, s.Unknown, ms, s.Anomalies)
	}
	fmt.Println("Distinct observations. Mean latency includes OK and SLOW samples only.")
	return 0
}
