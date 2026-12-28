package classic

import (
	"context"
	"pulsedash/internal/config"
	"strings"
	"testing"
)

func TestExplicitSourcesOnly(t *testing.T) {
	o, err := parse(nil)
	if err != nil || o.cfg.Docker || len(o.cfg.Databases)+len(o.cfg.Logs)+len(o.cfg.Targets) != 0 {
		t.Fatalf("unexpected defaults %+v", o)
	}
	d, err := parse([]string{"demo", "--config", "/does/not/exist", "--docker", "--mysql", "--url", "ignored"})
	if err != nil || !d.ui.Demo || d.cfg.Docker || len(d.cfg.Databases) != 0 || len(d.cfg.Targets) != 0 {
		t.Fatalf("demo not isolated %+v", d)
	}
}
func TestOptions(t *testing.T) {
	o, err := parse([]string{"check", "--json", "--url", "api=http://localhost:4000", "--url", "site=https://example.org", "--log", "api=server.log", "--container", "job", "--mysql", "--postgres"})
	if err != nil || !o.json || !o.cfg.Docker || len(o.cfg.Targets) != 2 || len(o.cfg.Databases) != 2 || o.cfg.Logs[0].Name != "api" {
		t.Fatal("option parsing", err)
	}
	_, err = parse([]string{"--url", "site=https://admin:private@example.org"})
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("credential leaked")
	}
	if run([]string{"--service", "bad\x1b[H"}) != 2 {
		t.Error("unsafe service filter")
	}
}
func TestCheckOnce(t *testing.T) {
	s := check(context.Background(), config.Config{})
	if len(s.Frames) != 1 || len(s.Latest().Readings) != 1 || s.Latest().Readings[0].Host == nil {
		t.Error("no host")
	}
}

func TestDockerLogScope(t *testing.T) {
	o, err := parse([]string{"--docker-log", "api"})
	if err != nil || !o.cfg.Docker || len(o.cfg.Containers) != 1 || o.cfg.Containers[0] != "api" {
		t.Fatal("monitoring scope widened")
	}
}
