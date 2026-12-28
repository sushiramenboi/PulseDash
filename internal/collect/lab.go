package collect

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/engine"
	"pulsedash/internal/model"
)

// Lab sends actual HTTP requests over in-process connections. No listener,
// resolver or external transport is used. Only the observation clock and
// dependencies are staged. Each upstream status is read over HTTP.
func Lab(ctx context.Context) (model.Timeline, error) {
	client := newWebClient()
	defer client.CloseIdleConnections()
	var broken atomic.Bool
	upstream := map[string]string{"storefront": "catalog", "catalog": "storage"}
	network := client.Transport.(*http.Transport)
	network.DialContext = func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			b.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(b))
			if err != nil {
				return
			}
			defer req.Body.Close()
			code := 200
			switch req.Host {
			case "members":
				code = 403 // An unrelated restricted endpoint must never open an outage.
			case "storage":
				if broken.Load() {
					code = 503
				}
			case "catalog", "storefront":
				sub, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+upstream[req.Host]+"/health", nil)
				resp, err := client.Do(sub)
				if err != nil {
					return
				}
				resp.Body.Close()
				if resp.StatusCode >= 500 {
					code = 502
				}
			default:
				return
			}
			fmt.Fprintf(b, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", code, http.StatusText(code))
		}()
		return a, nil
	}
	deps := map[string][]string{}
	for source, d := range upstream {
		deps[source] = []string{d}
	}
	e := engine.New(deps)
	start := time.Now().Add(-16 * time.Second)
	for second := 0; second <= 16; second++ {
		now := start.Add(time.Duration(second) * time.Second)
		broken.Store(second >= 3 && second < 10)
		// Stagger probes as in independent periodic monitors.
		for phase, name := range []string{"storage", "catalog", "storefront", "members"} {
			if phase%3 != second%3 {
				continue
			}
			r := probe(ctx, client, config.Target{Name: name, URL: "http://" + name + "/health", Timeout: 2, SlowMS: 1500})
			if ctx.Err() != nil {
				return model.Timeline{}, ctx.Err()
			}
			if r.Web == nil || r.Web.Status == 0 {
				return model.Timeline{}, errors.New("in-memory HTTP lab failed")
			}
			r.At = now
			e.Apply(model.Batch{Readings: []model.Reading{r}}, now)
		}
		e.Tick(now)
	}
	return e.Snapshot(), nil
}
