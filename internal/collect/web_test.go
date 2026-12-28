package collect

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

// Exercise real HTTP request serialization and response handling over an
// in-memory pipe. No ports, network, credentials or user services are required.
func pipeHTTP(t testing.TB, c *http.Client, fixture func(*http.Request, net.Conn)) {
	t.Helper()
	tr := c.Transport.(*http.Transport)
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			server.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			defer req.Body.Close()
			fixture(req, server)
		}()
		return client, nil
	}
	t.Cleanup(c.CloseIdleConnections)
}
func target() config.Target {
	return config.Target{Name: "api", URL: "http://localhost/health", Interval: 2, Timeout: 1, SlowMS: 500}
}

func TestHTTP(t *testing.T) {
	for _, code := range []int{200, 302, 401, 403, 404, 408, 429, 500, 504} {
		c := newWebClient()
		var called atomic.Int32
		pipeHTTP(t, c, func(req *http.Request, s net.Conn) {
			called.Add(1)
			if req.URL.Path != "/health" || req.Method != "GET" {
				t.Error("wrong request")
			}
			fmt.Fprintf(s, "HTTP/1.1 %d status\r\nContent-Length: 3\r\nLocation: http://else.invalid/\r\nConnection: close\r\n\r\nabc", code)
		})
		r := probe(context.Background(), c, target())
		if called.Load() != 1 || r.Web.Status != code || r.Web.Bytes != 3 || r.Web.FirstByte < 0 || ((r.State == model.Down) != (code >= 500 || code == 408)) {
			t.Fatalf("code %d %+v", code, r)
		}
	}
}

func TestHTTPLimitsAndCancel(t *testing.T) {
	c := newWebClient()
	pipeHTTP(t, c, func(_ *http.Request, s net.Conn) {
		time.Sleep(10 * time.Millisecond)
		fmt.Fprint(s, "HTTP/1.1 200 OK\r\nContent-Length: 300000\r\n\r\n", strings.Repeat("a", 300000))
	})
	a := target()
	a.SlowMS = 1
	if r := probe(context.Background(), c, a); !r.Web.Truncated || r.State != model.Slow {
		t.Fatalf("expected capped slow response %+v", r)
	}
	c = newWebClient()
	pipeHTTP(t, c, func(_ *http.Request, s net.Conn) { io.Copy(io.Discard, s) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if r := probe(ctx, c, target()); r.State != model.Down || !strings.Contains(r.Detail, "timed out") {
		t.Fatalf("%+v", r)
	}
}

func TestParallelScheduler(t *testing.T) {
	var running, peak atomic.Int32
	ready := make(chan struct{}, 8)
	gate := make(chan struct{})
	c := config.Config{}
	for i := 0; i < 128; i++ {
		v := target()
		v.Timeout = 3
		v.Name = fmt.Sprintf("svc%d", i)
		v.URL = "http://" + v.Name + ".invalid/health"
		c.Targets = append(c.Targets, v)
	}
	client := newWebClient()
	pipeHTTP(t, client, func(_ *http.Request, s net.Conn) {
		n := running.Add(1)
		for p := peak.Load(); p < n; p = peak.Load() {
			if peak.CompareAndSwap(p, n) {
				break
			}
		}
		select {
		case ready <- struct{}{}:
		default:
		}
		<-gate
		running.Add(-1)
		fmt.Fprint(s, "HTTP/1.1 204 OK\r\nConnection: close\r\n\r\n")

	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	set := start(ctx, c, true, client)
	// The host must be available while eight HTTP connections are stalled.
	select {
	case b := <-set.Data:
		if len(b.Readings) == 0 || b.Readings[0].Host == nil {
			t.Error("expected host first")
		}
	case <-ctx.Done():
		t.Fatal("stalled scheduler")
	}
	for i := 0; i < 8; i++ {
		select {
		case <-ready:
		case <-ctx.Done():
			close(gate)
			t.Fatal("scheduler never reached eight workers")
		}
	}
	close(gate)
	n := 0
	for b := range set.Data {
		for _, r := range b.Readings {
			if r.Web == nil || r.Web.Status != http.StatusNoContent || (r.State != model.Slow && r.State != model.OK) {
				t.Error(r)
			}
			n++
		}
	}
	if n != 128 || peak.Load() != 8 {
		t.Fatalf("n=%d concurrency=%d", n, peak.Load())
	}
}
func TestShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	set := Start(ctx, config.Config{}, false)
	cancel()
	select {
	case <-set.Done:
	case <-time.After(time.Second):
		t.Fatal("collector did not stop")
	}
}
