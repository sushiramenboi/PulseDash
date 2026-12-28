package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLimits(t *testing.T) {
	bad := []Config{
		{Targets: []Target{{Name: "a", URL: "https://foo:secret@site.invalid"}}},
		{Targets: []Target{{Name: "a", URL: "https://site.invalid/health?token=secret"}}},
		{Targets: []Target{{Name: "a", URL: "file:///etc/hosts"}}},
		{Targets: []Target{{Name: "a", URL: "https://site.invalid", Interval: 1}}},
		{Targets: []Target{{Name: "a", URL: "http://localhost/", Interval: 1, Timeout: 2}}},
		{Targets: []Target{{Name: "host", URL: "http://localhost/"}}},
		{Targets: []Target{{Name: "a", URL: "http://localhost/"}, {Name: "a", URL: "http://localhost/"}}},
		{Databases: []Database{{Name: "db", Engine: "postgres", User: "a", Database: "host=example.com"}}},
		{Databases: []Database{{Name: "db", Engine: "mysql", User: "a", PasswordEnv: "PATH"}}},
		{Docker: true, DockerLogs: []string{"../secrets"}},
		{Docker: true, Containers: []string{"a?all=1"}},
		{Targets: make([]Target, 129)},
		{Depends: map[string][]string{"a": {"a"}}},
	}
	for i, c := range bad {
		if c.Validate() == nil {
			t.Errorf("accepted unsafe config %d", i)
		}
	}
}
func TestConfigDefaults(t *testing.T) {
	c := Config{Targets: []Target{{Name: "a", URL: "http://[::1]:3000/"}, {Name: "b", URL: "https://example.invalid/"}}, Databases: []Database{{Name: "pg", Engine: "postgres"}}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Targets[0].Interval != 5 || c.Targets[1].Interval != 30 || c.Databases[0].Port != 5432 {
		t.Fatalf("%+v", c)
	}
}
func TestRead(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "test.json")
	for _, invalid := range []string{`{"fake":true}`, `{}{}`, `{"logs":"wrong"}`} {
		if err := os.WriteFile(name, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(name); err == nil {
			t.Fatal("expected failure")
		}
	}
	if err := os.WriteFile(name, []byte(`{"logs":[{"name":"app","path":"app.log"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Read(name)
	if err != nil || c.Logs[0].Path != filepath.Join(dir, "app.log") {
		t.Fatal("log paths should be relative to configuration")
	}
	sample, err := Read("../../examples/demo-shop.local.example.json")
	if err != nil || sample.Validate() != nil {
		t.Fatal("invalid example")
	}
}
