// Package config validates explicit, read-only monitoring targets.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Target struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Interval int    `json:"interval_seconds"`
	Timeout  int    `json:"timeout_seconds"`
	SlowMS   int    `json:"slow_ms"`
}

func (t Target) Local() bool {
	u, err := url.Parse(t.URL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()
}
func (t Target) Every() time.Duration { return time.Duration(t.Interval) * time.Second }

type Log struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Database struct {
	Name        string `json:"name"`
	Engine      string `json:"engine"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Database    string `json:"database"`
	PasswordEnv string `json:"password_env"`
}
type Config struct {
	Targets    []Target            `json:"targets"`
	Logs       []Log               `json:"logs"`
	Databases  []Database          `json:"databases"`
	Docker     bool                `json:"docker"`
	Containers []string            `json:"containers"`
	DockerLogs []string            `json:"docker_logs"`
	Depends    map[string][]string `json:"depends_on"`
}

func Read(file string) (Config, error) {
	var c Config
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return c, errors.New("could not open configuration")
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 256<<10 {
		return c, errors.New("expected a regular configuration file up to 256 KiB")
	}
	d := json.NewDecoder(io.LimitReader(f, 256<<10))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return c, errors.New("invalid JSON configuration or unknown field, see examples/")
	}
	for i, l := range c.Logs {
		if l.Path != "" && !filepath.IsAbs(l.Path) {
			c.Logs[i].Path = filepath.Join(filepath.Dir(file), l.Path)
		}
	}
	return c, nil
}

var label = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)
var dbID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}$`)
var env = regexp.MustCompile(`^PULSE_[A-Z0-9_]{1,60}$`)
var container = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func ContainerName(s string) bool { return container.MatchString(s) }
func validNode(n string) bool {
	return label.MatchString(n) || (strings.HasPrefix(n, "docker/") && ContainerName(strings.TrimPrefix(n, "docker/")))
}

func (c *Config) Validate() error {
	if len(c.Targets) > 128 || len(c.Logs) > 16 || len(c.Databases) > 8 || len(c.Containers) > 16 || len(c.DockerLogs) > 8 || len(c.Depends) > 80 {
		return errors.New("too many sources, see configuration limits in README")
	}
	names := map[string]bool{"host": true, "docker": true}
	valid := func(n string) bool {
		if !label.MatchString(n) || names[n] {
			return false
		}
		names[n] = true
		return true
	}
	for i := range c.Targets {
		t := &c.Targets[i]
		u, err := url.Parse(t.URL)
		if !valid(t.Name) || len(t.URL) > 2048 || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
			return fmt.Errorf("invalid target %d, use unique names and HTTP(S) URLs without credentials, queries or fragments", i+1)
		}
		if u.Port() != "" {
			n, err := strconv.Atoi(u.Port())
			if err != nil || n < 1 || n > 65535 {
				return fmt.Errorf("invalid port on %s", t.Name)
			}
		}
		if t.Interval == 0 {
			t.Interval = 30
			if t.Local() {
				t.Interval = 5
			}
		}
		if t.Timeout == 0 {
			t.Timeout = min(4, t.Interval)
		}
		if t.SlowMS == 0 {
			t.SlowMS = 750
		}
		if t.Interval < 1 || t.Interval > 3600 || (!t.Local() && t.Interval < 5) || t.Timeout < 1 || t.Timeout > min(30, t.Interval) || t.SlowMS < 1 || t.SlowMS > 60000 {
			return fmt.Errorf("invalid interval, timeout or slow_ms on %s", t.Name)
		}
	}
	for i := range c.Databases {
		d := &c.Databases[i]
		if !valid(d.Name) || (d.Engine != "postgres" && d.Engine != "mysql") {
			return fmt.Errorf("invalid database %d", i+1)
		}
		if d.Port == 0 {
			d.Port = 5432
			if d.Engine == "mysql" {
				d.Port = 3306
			}
		}
		if d.Port < 1 || d.Port > 65535 || d.User != "" && !dbID.MatchString(d.User) || d.Database != "" && !dbID.MatchString(d.Database) || d.PasswordEnv != "" && !env.MatchString(d.PasswordEnv) || d.User == "" && (d.PasswordEnv != "" || d.Database != "") {
			return fmt.Errorf("invalid database options for %s", d.Name)
		}
		if d.User != "" && d.Database == "" && d.Engine == "postgres" {
			d.Database = "postgres"
		}
	}
	seenLog := map[string]bool{}
	for _, l := range c.Logs {
		if !label.MatchString(l.Name) || l.Name == "host" || l.Name == "docker" || l.Path == "" || seenLog[l.Name] {
			return errors.New("invalid application log name or path")
		}
		seenLog[l.Name] = true
	}
	if len(c.Containers)+len(c.DockerLogs) > 0 && !c.Docker {
		return errors.New("container selection requires Docker monitoring")
	}
	for _, list := range [][]string{c.Containers, c.DockerLogs} {
		seen := map[string]bool{}
		for _, n := range list {
			if !ContainerName(n) || seen[n] {
				return errors.New("invalid or duplicate container name")
			}
			seen[n] = true
		}
	}
	for k, vs := range c.Depends {
		if !validNode(k) || len(vs) > 32 {
			return errors.New("invalid dependency entry")
		}
		for _, v := range vs {
			if !validNode(v) || v == k {
				return errors.New("invalid dependency name or self-reference")
			}
		}
	}
	return nil
}

func ValidFilter(name string) bool { return name == "" || validNode(name) }
