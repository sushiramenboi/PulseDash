package collect

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"pulsedash/internal/config"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"pulsedash/internal/model"
)

func TestWebClassifications(t *testing.T) {
	for _, tc := range []struct {
		code          int
		state, result string
	}{
		{200, model.OK, "success"}, {301, model.OK, "redirect"},
		{401, model.Denied, "auth_required"}, {403, model.Denied, "access_denied"},
		{404, model.Rejected, "not_found"}, {405, model.Rejected, "client_error"},
		{429, model.Limited, "rate_limited"}, {503, model.Down, "server_error"},
		{504, model.Down, "http_timeout"}, {408, model.Down, "http_timeout"},
	} {
		c := newWebClient()
		pipeHTTP(t, c, func(req *http.Request, s net.Conn) {
			fmt.Fprintf(s, "HTTP/1.1 %d response\r\nRetry-After: 65\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", tc.code)
		})
		r := probe(context.Background(), c, target())
		if r.State != tc.state || r.Web.Result != tc.result || (r.Web.RetryAfter == 65) != (tc.code == 429 || tc.code == 503) {
			t.Errorf("%+v %+v", r, r.Web)
		}
	}
}

func TestBlockedWithTruncatedBody(t *testing.T) {
	c := newWebClient()
	pipeHTTP(t, c, func(_ *http.Request, s net.Conn) {
		fmt.Fprint(s, "HTTP/1.1 403 Forbidden\r\nContent-Length: 100\r\n\r\nDenied")
	})
	r := probe(context.Background(), c, target())
	if r.State != model.Denied || r.Web.Status != 403 || !strings.Contains(r.Detail, "Access denied") {
		t.Fatal(r)
	}
}

func TestTransportFailure(t *testing.T) {
	for _, tc := range []struct {
		err           error
		result, state string
	}{
		{&net.DNSError{IsTimeout: true}, "dns_timeout", model.Down},
		{&net.DNSError{}, "dns_error", model.Down},
		{&tls.CertificateVerificationError{}, "tls_error", model.Down},
		{syscall.ECONNREFUSED, "connection_refused", model.Down},
		{os.ErrPermission, "network_denied", model.Unknown},
		{context.DeadlineExceeded, "timeout", model.Down},
		{context.Canceled, "canceled", model.Unknown},
		{errors.New("secret"), "connection_error", model.Down},
	} {
		result, state, detail := transportFailure(tc.err, 0)
		if result != tc.result || state != tc.state || strings.Contains(detail, "secret") {
			t.Errorf("%s %s %s", result, state, detail)
		}
	}
}

func TestBackoff(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for v, want := range map[string]int{"30": 30, "bogus": 0, "-1": 0, "90000": 86400, now.Add(7 * time.Minute).Format(http.TimeFormat): 420, now.Add(-time.Hour).Format(http.TimeFormat): 0} {
		if retrySeconds(v, now) != want {
			t.Errorf("bad backoff %s", v)
		}
	}
}

func TestLabCausalChain(t *testing.T) {
	d, err := Lab(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := d.Grouped()
	if len(g.Incidents) != 1 || len(d.Incidents) != 3 {
		t.Fatalf("%+v", d.Incidents)
	}
	i := g.Incidents[0]
	ranked := g.Rank(i)
	if !slices.Equal(ranked[0].Path, []string{"storefront", "catalog", "storage"}) || i.Recovered.Sub(i.At) != 6*time.Second {
		t.Fatal(i, ranked)
	}
	if r, _ := g.Latest().Find("members"); r.State != model.Denied {
		t.Fatal(r)
	}
	atFailure := d.Through(i.At).Grouped()
	if r, _ := atFailure.Latest().Find(i.Source); r.Web.Status != 502 || !atFailure.Incidents[0].Recovered.IsZero() {
		t.Fatal(r)
	}
	for _, ev := range i.Evidence {
		if ev.Source == "members" {
			t.Fatal("unrelated 403 included")
		}
	}
}

// This measures one round of 128 HTTP/1.1 probes, including parsing, over
// local in-process pipes. There is no socket, host polling or Internet here.
func BenchmarkHTTP128(b *testing.B) {
	c := newWebClient()
	pipeHTTP(b, c, func(_ *http.Request, s net.Conn) {
		fmt.Fprint(s, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 2\r\n\r\nok")
	})
	targets := make([]config.Target, 128)
	for i := range targets {
		targets[i] = target()
		targets[i].URL = fmt.Sprintf("http://test%d.invalid/", i)
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		var wg sync.WaitGroup
		for k := 0; k < 8; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := k; i < len(targets); i += 8 {
					if probe(ctx, c, targets[i]).Web.Status != 200 {
						b.Error("failed probe")
					}
				}
			}()
		}
		wg.Wait()
	}
}
