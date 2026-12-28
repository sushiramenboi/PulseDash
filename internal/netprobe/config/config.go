// Package config reads the documented flat subset of TOML. Configuration is
// explicit: no implicit file search or writes to a user's home directory.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"pulsedash/internal/netprobe/source"
	"os"
	"strconv"
	"strings"
	"time"
)

const Example = `# NetScope · local, read-only, 15 minutes of in-memory history
interface = "auto"
interval = "500ms"
window = "1m"
color = true
`

type Options struct {
	Interface        string
	Interval, Window time.Duration
	Color            bool
}

func Default() Options {
	return Options{Interface: "auto", Interval: 500 * time.Millisecond, Window: time.Minute, Color: true}
}

func (o Options) Validate() error {
	if !source.ValidName(o.Interface) {
		return errors.New("invalid interface name")
	}
	if o.Interval < 250*time.Millisecond || o.Interval > 2*time.Second {
		return errors.New("interval must be between 250ms and 2s")
	}
	if o.Window < 5*time.Second || o.Window > 15*time.Minute {
		return errors.New("window must be between 5s and 15m")
	}
	return nil
}

func (o *Options) File(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > 65536 {
		return errors.New("config must be a regular file under 64 KiB")
	}
	return o.Read(f)
}
func (o *Options) Read(r io.Reader) error {
	s := bufio.NewScanner(r)
	seen := map[string]bool{}
	for n := 1; s.Scan(); n++ {
		line, _, _ := strings.Cut(s.Text(), "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, v, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		v = strings.TrimSpace(v)
		if !ok || seen[key] {
			return fmt.Errorf("config line %d: malformed or duplicate key", n)
		}
		seen[key] = true
		if key == "color" {
			if v != "true" && v != "false" {
				return fmt.Errorf("config line %d: expected true or false", n)
			}
			o.Color = v == "true"
			continue
		}
		if !strings.HasPrefix(v, "\"") {
			return fmt.Errorf("config line %d: expected quoted string", n)
		}
		value, err := strconv.Unquote(v)
		if err != nil {
			return fmt.Errorf("config line %d: invalid string", n)
		}
		switch key {
		case "interface":
			o.Interface = value
		case "interval":
			o.Interval, err = time.ParseDuration(value)
		case "window":
			o.Window, err = time.ParseDuration(value)
		default:
			return fmt.Errorf("config line %d: unknown key %q", n, key)
		}
		if err != nil {
			return fmt.Errorf("config line %d: invalid duration", n)
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	return o.Validate()
}
func (o *Options) Environment() error {
	if v := os.Getenv("NETSCOPE_INTERFACE"); v != "" {
		o.Interface = v
	}
	if v := os.Getenv("NETSCOPE_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return errors.New("invalid NETSCOPE_INTERVAL")
		}
		o.Interval = d
	}
	if os.Getenv("NO_COLOR") != "" {
		o.Color = false
	}
	return nil
}
