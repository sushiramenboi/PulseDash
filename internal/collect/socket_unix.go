//go:build darwin || linux

package collect

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func dialDocker(ctx context.Context, path string) (net.Conn, error) {
	d := net.Dialer{Timeout: time.Second}
	return d.DialContext(ctx, "unix", path)
}
func socket() string {
	home, _ := os.UserHomeDir()
	if home != "" {
		path := filepath.Join(home, ".docker/run/docker.sock")
		if f, err := os.Stat(path); err == nil && f.Mode()&os.ModeSocket != 0 {
			return path
		}
	}
	return "/var/run/docker.sock"
}

// Only local Unix sockets are eligible. Never follow a TCP Docker context.
func endpoints(preference string) []endpoint {
	home, _ := os.UserHomeDir()
	var options []endpoint
	add := func(k, base, rel string) {
		if !filepath.IsAbs(base) {
			return
		}
		p := filepath.Join(base, rel)
		if slices.ContainsFunc(options, func(e endpoint) bool { return e.path == p }) {
			return
		}
		options = append(options, endpoint{k, p})
	}
	if preference != "system" {
		add("runtime", os.Getenv("XDG_RUNTIME_DIR"), "docker.sock")
		add("rootless", fmt.Sprintf("/run/user/%d", os.Getuid()), "docker.sock")
		add("desktop", home, ".docker/run/docker.sock")
		add("desktop-linux", home, ".docker/desktop/docker.sock")
		add("colima", home, ".colima/default/docker.sock")
		add("user", home, ".docker/docker.sock")
	}
	if preference != "user" {
		add("system", "/var/run", "docker.sock")
		add("run", "/run", "docker.sock")
	}
	return options
}

func SocketPresent() bool {
	f, err := os.Stat(socket())
	return err == nil && f.Mode()&os.ModeSocket != 0
}
