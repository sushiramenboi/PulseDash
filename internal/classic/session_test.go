package classic

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/model"
)

func TestUniversalCommands(t *testing.T) {
	o, err := parse([]string{"web", "https://example.org/", "https://example.org/health", "http://127.0.0.1:3000", "--record", "test.pulse", "--retain", "1h"})
	if err != nil || len(o.cfg.Targets) != 3 || o.cfg.Targets[0].Name != "example.org" || o.cfg.Targets[1].Name != "example.org-2" || !o.cfg.Targets[2].Local() || o.retain != time.Hour {
		t.Fatal(o, err)
	}
	for _, v := range [][]string{
		{"web", "https://host.invalid/a?key=secret"},
		{"replay", "sample.pulse", "--docker"},
		{"history", "sample.pulse", "--record", "new.pulse"},
		{"lab", "--config", "app.json"},
		{"lab", "--url", "site=http://localhost/"},
		{"watch", "--once"},
		{"watch", "--duration", "-1s"},
		{"demo", "--record", "d.pulse", "--retain", "1s"},
		{"check", "--id", "3"},
	} {
		if _, err := parse(v); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("bad arguments accepted or leaked %v", v)
		}
	}
	d, err := parse([]string{"demo", "--demo=false", "--url", "abc=http://localhost/"})
	if err != nil || !d.ui.Demo || len(d.cfg.Targets) > 0 {
		t.Fatal("demo isolation")
	}
}

func TestLocalAlerts(t *testing.T) {
	var out bytes.Buffer
	s := stream{mode: "live", out: json.NewEncoder(&out)}
	for _, state := range []string{model.Denied, model.Denied, model.OK, model.Down, model.Down, model.OK} {
		r := model.Reading{Name: "api", Kind: "web", State: state, Detail: "private detail"}
		s.write(model.Timeline{Frames: []model.Frame{{At: time.Now(), Readings: []model.Reading{r}}}, Events: []model.Event{{Message: "private data"}}})
	}
	if s.err != nil || strings.Contains(out.String(), "private") {
		t.Fatal("stream failure")
	}
	decoder := json.NewDecoder(&out)
	for _, event := range []string{"restricted", "changed", "problem", "recovered"} {
		var a alert
		if err := decoder.Decode(&a); err != nil || a.Event != event || a.Name != "api" {
			t.Fatal(err, a)
		}
	}
	if decoder.More() {
		t.Error("duplicate alerts")
	}
}

func TestOfflineCLI(t *testing.T) {
	for _, args := range [][]string{
		{"lab", "--json"}, {"demo", "--once"}, {"map", "--demo", "--once"},
		{"watch", "--demo", "--duration", "10ms"}, {"watch", "--duration", "20ms"},
		{"web", "--demo", "--once"}, {"dashboard", "--demo", "--once"},
		{"config", "init"}, {"config", "validate", "--config", "../../examples/services.local.example.json"},
		{"check", "--json", "--demo"}, {"version"}, {"--help"},
	} {
		want := 0
		if args[0] == "check" {
			want = 1
		}
		if got := run(args); got != want {
			t.Fatal(args, got)
		}
	}
}
