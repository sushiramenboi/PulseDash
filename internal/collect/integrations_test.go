package collect

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

func TestDockerInventoryAndStats(t *testing.T) {
	d := newDocker()
	pipeHTTP(t, d.client, func(r *http.Request, conn net.Conn) {
		if r.Method != "GET" {
			t.Errorf("non-read operation %s", r.Method)
		}
		body := ""
		switch r.URL.RequestURI() {
		case "/containers/json?all=1":
			body = `[{"Id":"abc","Names":["/api"],"State":"running","Status":"Up (healthy)"},{"Id":"def","Names":["/job"],"State":"exited"},{"Id":"ghi","Names":["/extra"],"State":"running"}]`
		case "/containers/abc/stats?stream=false&one-shot=true":
			body = `{"cpu_stats":{"cpu_usage":{"total_usage":300},"system_cpu_usage":1500,"online_cpus":4},"memory_stats":{"usage":1200,"limit":10000,"stats":{"inactive_file":200}},"networks":{"eth0":{"rx_bytes":33,"tx_bytes":44}},"blkio_stats":{"io_service_bytes_recursive":[{"op":"Read","value":910}]}}`
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	})
	old := cpuStats{System: 1000}
	old.Usage.Total = 200
	d.previous["abc"] = old
	batch := d.inventory(context.Background(), []string{"api", "job", "missing"})
	if !batch.Docker || len(batch.Readings) != 3 {
		t.Fatalf("inventory %+v", batch)
	}
	c := batch.Readings[0].Container
	if c.CPU != 80 || c.Memory != 1000 || c.RX != 33 || c.TX != 44 || c.Read != 910 || c.Health != "healthy" {
		t.Fatalf("stats %+v", c)
	}
	if batch.Readings[1].State != model.Down || batch.Readings[2].State != model.Down {
		t.Fatal("missing failed containers")
	}
}

func TestDockerUnavailable(t *testing.T) {
	d := newDocker()
	d.client.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, io.ErrClosedPipe }
	r := d.inventory(context.Background(), nil)
	if !r.Docker || r.Readings[0].State != model.Unknown {
		t.Fatal("lost socket must be unknown")
	}
}

func TestDockerLogFraming(t *testing.T) {
	var wire bytes.Buffer
	add := func(k byte, s string) {
		header := []byte{k, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(header[4:], uint32(len(s)))
		wire.Write(header)
		wire.WriteString(s)
	}
	add(1, "2026-12-27T00:00:00Z part")
	add(2, "error timed out\n")
	add(1, "ial\n")
	var ev []model.Event
	send := func(b model.Batch) { ev = append(ev, b.Events...) }
	if err := streamDocker(context.Background(), &wire, "docker/api", send); err != io.EOF {
		t.Fatal(err)
	}
	if len(ev) != 2 || ev[0].Level != model.Error || ev[1].Message != "partial" || ev[1].Origin.IsZero() {
		t.Fatalf("mixed streams %+v", ev)
	}
	streamDocker(context.Background(), strings.NewReader("plaintext\n"), "docker/api", send)
	if len(ev) != 3 || ev[2].Message != "plaintext" {
		t.Error("TTY format lost")
	}
}

func TestDatabaseProtocols(t *testing.T) {
	for _, engine := range []string{"postgres", "mysql"} {
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(time.Second))
		b.SetDeadline(time.Now().Add(time.Second))
		go func() {
			defer b.Close()
			if engine == "postgres" {
				buf := make([]byte, 8)
				io.ReadFull(b, buf)
				if !bytes.Equal(buf, []byte{0, 0, 0, 8, 4, 210, 22, 47}) {
					t.Error("unexpected PostgreSQL packet")
				}
				b.Write([]byte{'S'})
			} else {
				b.Write([]byte{10, 0, 0, 0, 10})
			}
		}()
		if !greeting(a, engine) {
			t.Error(engine)
		}
		a.Close()
	}
}
func TestCredentialsNotInArguments(t *testing.T) {
	t.Setenv("PULSE_PASSWORD", "fake-test-only")
	for _, name := range []string{"postgres", "mysql"} {
		d := config.Database{Engine: name, User: "monitor", Port: 3306, PasswordEnv: "PULSE_PASSWORD"}
		c, err := statsCommand(context.Background(), d)
		if err != nil || strings.Contains(strings.Join(c.Args, " "), "fake-test-only") || !strings.Contains(strings.Join(c.Args, " "), "127.0.0.1") {
			t.Fatal("unsafe arguments")
		}
		if !slices.Contains(c.Env, "HOME="+os.DevNull) {
			t.Error("client profile not isolated")
		}
	}
}

func TestAuthenticatedQueryFixtures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix-only stand-in client scripts")
	}
	// Stand-in clients return the exact three-column format. No real database.
	dir := t.TempDir()
	for _, bin := range []string{"psql", "mysql"} {
		if err := os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\nprintf '12\\t3\\t2\\n'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	for _, kind := range []string{"mysql", "postgres"} {
		d := config.Database{Engine: kind, User: "monitor"}
		r := model.Reading{State: model.Unknown, DB: &model.Database{Engine: kind}}
		queryStats(context.Background(), d, &r)
		if !r.DB.Authenticated || r.DB.Sessions != 12 || r.DB.Active != 3 || r.DB.Waiting != 2 || r.State != model.Slow {
			t.Fatalf("query adapter %s: %+v", kind, r)
		}
	}
}
