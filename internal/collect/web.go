package collect

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

func newWebClient() *http.Client {
	t := &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 4, IdleConnTimeout: 90 * time.Second,
		DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, ForceAttemptHTTP2: true}
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func probe(ctx context.Context, c *http.Client, t config.Target) model.Reading {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(t.Timeout)*time.Second)
	defer cancel()
	r := model.Reading{Name: t.Name, Kind: "web", Local: t.Local(), State: model.Down}
	w := model.Web{DNS: -1, Connect: -1, TLS: -1, FirstByte: -1}
	start := time.Now()
	// Hooks may be concurrent and may outlive the round trip. Copy before publishing.
	var mu sync.Mutex
	var dns, connect, handshake time.Time
	trace := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { mu.Lock(); defer mu.Unlock(); dns = time.Now() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			mu.Lock()
			defer mu.Unlock()
			if !dns.IsZero() {
				w.DNS = ms(time.Since(dns))
			}
		},
		ConnectStart: func(string, string) {
			mu.Lock()
			defer mu.Unlock()
			if connect.IsZero() {
				connect = time.Now()
			}
		},
		ConnectDone: func(_, _ string, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err == nil && !connect.IsZero() && w.Connect < 0 {
				w.Connect = ms(time.Since(connect))
			}
		},
		TLSHandshakeStart: func() { mu.Lock(); defer mu.Unlock(); handshake = time.Now() },
		TLSHandshakeDone: func(_ tls.ConnectionState, _ error) {
			mu.Lock()
			defer mu.Unlock()
			if !handshake.IsZero() {
				w.TLS = ms(time.Since(handshake))
			}
		},
		GotConn:              func(info httptrace.GotConnInfo) { mu.Lock(); defer mu.Unlock(); w.Reused = info.Reused },
		GotFirstResponseByte: func() { mu.Lock(); defer mu.Unlock(); w.FirstByte = ms(time.Since(start)) },
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, t.URL, nil)
	if err != nil {
		r.State, r.Detail = model.Unknown, "Invalid HTTP target"
		return r
	}
	req.Header.Set("User-Agent", "PulseCLI/0.2")
	resp, err := c.Do(req)
	mu.Lock()
	v := w
	mu.Unlock()
	if err == nil {
		defer resp.Body.Close()
		v.Status = resp.StatusCode
		if v.Status == http.StatusTooManyRequests || v.Status == http.StatusServiceUnavailable {
			v.RetryAfter = retrySeconds(resp.Header.Get("Retry-After"), time.Now())
		}
		if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
			days := int(time.Until(resp.TLS.PeerCertificates[0].NotAfter).Hours() / 24)
			v.CertDays = &days
		}
		const limit = 256 << 10
		v.Bytes, err = io.Copy(io.Discard, io.LimitReader(resp.Body, limit+1))
		v.Truncated = v.Bytes > limit
	}
	r.At = time.Now()
	r.Latency = ms(r.At.Sub(start))
	r.Web = &v
	// A 4xx is a definite answer even if the server closes its body early.
	if err != nil && !(v.Status >= 400 && v.Status < 500) {
		v.Result, r.State, r.Detail = transportFailure(err, v.Status)
		return r
	}
	v.Result, r.State, r.Detail = response(v.Status)
	if r.State == model.OK && r.Latency >= float64(t.SlowMS) {
		r.State = model.Slow
		r.Detail += fmt.Sprintf(" · %.0f ms ≥ %d ms", r.Latency, t.SlowMS)
	}
	if v.RetryAfter > 0 {
		r.Detail += fmt.Sprintf(" · retry in ≥%ds", v.RetryAfter)
	}
	if v.Truncated {
		r.Detail += " · body capped"
	}
	return r
}

func response(status int) (result, state, detail string) {
	state = model.Down
	switch {
	case status >= 200 && status < 300:
		result, state = "success", model.OK
	case status >= 300 && status < 400:
		result, state = "redirect", model.OK
	case status == 401 || status == 407:
		result, state = "auth_required", model.Denied
	case status == 403 || status == 451:
		result, state = "access_denied", model.Denied
	case status == 429:
		result, state = "rate_limited", model.Limited
	case status == 404 || status == 410:
		result, state = "not_found", model.Rejected
	case status == 408 || status == 504:
		result = "http_timeout"
	case status >= 400 && status < 500:
		result, state = "client_error", model.Rejected
	case status >= 500 && status < 600:
		result = "server_error"
	default:
		result, state = "unexpected_status", model.Unknown
	}
	detail = fmt.Sprintf("HTTP %d", status)
	if status >= 300 {
		text := http.StatusText(status)
		if result == "access_denied" {
			text = "Access denied"
		}
		if result == "rate_limited" {
			text = "Rate limited"
		}
		if text != "" {
			detail += " · " + text
		}
	}
	return
}

func transportFailure(err error, status int) (string, string, string) {
	var dnsErr *net.DNSError
	var cert *tls.CertificateVerificationError
	var badTLS tls.RecordHeaderError
	var network net.Error
	switch {
	case errors.Is(err, os.ErrPermission):
		return "network_denied", model.Unknown, "Local network access denied"
	case errors.Is(err, context.Canceled):
		return "canceled", model.Unknown, "Check canceled"
	case errors.As(err, &dnsErr):
		if dnsErr.Timeout() {
			return "dns_timeout", model.Down, "DNS lookup timed out"
		}
		return "dns_error", model.Down, "DNS lookup failed"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return "timeout", model.Down, "Request timed out"
	case errors.As(err, &cert), errors.As(err, &badTLS):
		return "tls_error", model.Down, "TLS verification or handshake failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused", model.Down, "Connection refused"
	case status != 0:
		return "incomplete", model.Down, fmt.Sprintf("HTTP %d · incomplete response", status)
	default:
		return "connection_error", model.Down, "Connection or TLS failed"
	}
}

// An untrusted response cannot schedule earlier probes or block other sources.
func retrySeconds(value string, now time.Time) int {
	if n, err := strconv.ParseUint(value, 10, 32); err == nil {
		return int(min(n, 86400))
	}
	if t, err := http.ParseTime(value); err == nil && t.After(now) {
		return min(86400, int(math.Ceil(t.Sub(now).Seconds())))
	}
	return 0
}
