package collect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUserDockerCandidates(t *testing.T) {
	if runtime.GOOS == "windows" {
		for _, ep := range endpoints("auto") {
			if !strings.HasPrefix(ep.path, `\\.\pipe\docker`) {
				t.Fatal(ep)
			}
		}
		return
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DOCKER_HOST", "tcp://fixture.invalid:2375")
	for _, pref := range []string{"user", "system", "auto"} {
		user, system := false, false
		for _, ep := range endpoints(pref) {
			if !filepath.IsAbs(ep.path) || !strings.HasSuffix(ep.path, "docker.sock") {
				t.Fatal(ep)
			}
			if ep.kind == "system" {
				system = true
			}
			if ep.kind == "runtime" {
				user = true
			}
		}
		if (pref != "system") != user || (pref != "user") != system {
			t.Fatal(pref, endpoints(pref))
		}
	}
}

func TestDockerSocketSelection(t *testing.T) {
	// Exercise Docker HTTP responses over in-memory pipes. The test
	// never opens a real daemon socket, even when Docker is running.
	open := func(ep endpoint) *dockerAPI {
		d := dockerAt(ep)
		if ep.kind == "missing" {
			d.client.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, os.ErrNotExist }
			return d
		}
		pipeHTTP(t, d.client, func(r *http.Request, conn net.Conn) {
			if r.Method != "GET" || r.URL.RequestURI() != "/containers/json?all=1" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
			}
			if ep.kind == "denied" {
				fmt.Fprint(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
			body := "[]"
			if ep.kind == "rootless" {
				body = `[{"Id":"123456789abc","Names":["/queue"],"Image":"registry.example/team/mysql:8","State":"exited","Ports":[{"PrivatePort":3306,"PublicPort":13306,"IP":"127.0.0.1","Type":"tcp"}]}]`
			}
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		})
		return d
	}
	empty := endpoint{"system", "system.sock"}
	user := endpoint{"rootless", "user.sock"}
	for _, order := range [][]endpoint{{empty, user}, {user, empty}, {{"missing", "no.sock"}, empty, user}} {
		d := selectEngine(context.Background(), order, nil, open)
		r := d.inventory(context.Background(), nil)
		d.client.CloseIdleConnections()
		if len(r.Readings) != 1 || r.Readings[0].Container == nil {
			t.Fatalf("no containers %+v", r)
		}
		c := r.Readings[0].Container
		if c.Running || c.Engine != "rootless" || c.Service != "mysql" || c.PortSummary() != "13306→3306" {
			t.Fatal(c)
		}
	}
	blocked := selectEngine(context.Background(), []endpoint{{"denied", "permission.sock"}, {"missing", "no.sock"}}, nil, open)
	defer blocked.client.CloseIdleConnections()
	batch := blocked.inventory(context.Background(), nil)
	if len(batch.Readings) != 1 || !strings.Contains(batch.Readings[0].Detail, "denied") {
		t.Fatalf("API denial must be visible: %+v", batch.Readings)
	}
	if !strings.Contains(dockerReason(os.ErrPermission), "denied") {
		t.Fatal("missing access message")
	}
}
