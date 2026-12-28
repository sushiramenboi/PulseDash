// Package collect runs isolated, cancelable sources. Each probe has at most
// one active request. Global semaphores bound socket and client process counts.
package collect

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/host"
	"pulsedash/internal/model"
)

type Session struct {
	Data chan model.Batch
	Logs chan model.Batch
	lost atomic.Uint64
	Done chan struct{}
}

func (s *Session) Lost() uint64 { return s.lost.Swap(0) }
func (s *Session) log(b model.Batch) {
	if len(b.Events) == 0 && b.Dropped == 0 {
		return
	}
	select {
	case s.Logs <- b:
	default:
		s.lost.Add(uint64(len(b.Events)) + b.Dropped)
	}
}

// Start runs one pass when once is set, or schedules independent repeat checks.
func Start(ctx context.Context, c config.Config, once bool) *Session {
	return start(ctx, c, once, newWebClient())
}
func start(ctx context.Context, c config.Config, once bool, client *http.Client) *Session {
	return startSession(ctx, c, once, client, true, nil)
}
func startSession(ctx context.Context, c config.Config, once bool, client *http.Client, includeHost bool, selected *dockerAPI) *Session {
	s := &Session{Data: make(chan model.Batch, 64), Logs: make(chan model.Batch, 16), Done: make(chan struct{})}
	var wg sync.WaitGroup
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	schedule := func(interval time.Duration, slots chan struct{}, fn func() model.Batch) {
		run(func() {
			for ctx.Err() == nil {
				if slots != nil {
					select {
					case slots <- struct{}{}:
					case <-ctx.Done():
						return
					}
				}
				start := time.Now()
				b := fn()
				var retry time.Duration
				if len(b.Readings) == 1 && b.Readings[0].Web != nil {
					retry = time.Duration(b.Readings[0].Web.RetryAfter) * time.Second
				}
				if !once {
					for i := range b.Readings {
						// Leave room for one late poll, then show a data gap.
						b.Readings[i].ValidFor = max(2*interval, 2*time.Second, retry+interval)
					}
				}
				if slots != nil {
					<-slots
				}
				select {
				case s.Data <- b:
				case <-ctx.Done():
					return
				}
				if once {
					return
				}
				// Skip missed periods instead of re-playing a backlog of probes.
				delay := interval - time.Since(start)
				if delay <= 0 {
					delay = interval
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(max(delay, retry)):
				}
			}
		})
	}
	if includeHost {
		var sampler host.Sampler
		schedule(500*time.Millisecond, nil, func() model.Batch {
			r := sampler.Sample()
			// Darwin can return a cached counter snapshot on short intervals.
			// Bounded retries avoid reporting a fabricated zero for one-shot CPU.
			for i := 0; once && r.Host.CPU < 0 && i < 4; i++ {
				select {
				case <-time.After(220 * time.Millisecond):
					r = sampler.Sample()
				case <-ctx.Done():
					return model.Batch{}
				}
			}
			return model.Batch{Readings: []model.Reading{r}}
		})

	}
	netSlots := make(chan struct{}, 8)
	for _, t := range c.Targets {
		schedule(t.Every(), netSlots, func() model.Batch { return model.Batch{Readings: []model.Reading{probe(ctx, client, t)}} })
	}
	dbSlots := make(chan struct{}, 2)
	for _, db := range c.Databases {
		interval := 5 * time.Second
		// Avoid frequent unauthenticated connections on a local server.
		if db.User == "" {
			interval = 30 * time.Second
		}
		schedule(interval, dbSlots, func() model.Batch { return model.Batch{Readings: []model.Reading{database(ctx, db)}} })
	}
	var docker *dockerAPI
	if c.Docker {
		docker = selected
		if docker == nil {
			docker = newDocker()
		}
		schedule(3*time.Second, nil, func() model.Batch { return docker.inventory(ctx, c.Containers) })
		if !once {
			for _, name := range c.DockerLogs {
				run(func() { docker.logs(ctx, name, s.log) })
			}
		}
	}
	for _, l := range c.Logs {
		run(func() {
			t := tail{cfg: l}
			first := true
			for ctx.Err() == nil {
				wasFailed := t.failed
				b := t.read()
				if first || t.failed != wasFailed {
					first = false
					r := model.Reading{Name: "log/" + l.Name, Kind: "file", State: model.OK, Detail: "Following new lines"}
					if once {
						r.Detail = "Readable"
					}
					if t.failed {
						r.State = model.Unknown
						r.Detail = "File unavailable"
					}
					select {
					case s.Data <- model.Batch{Readings: []model.Reading{r}}:
					case <-ctx.Done():
					}
					if once {
						return
					}
				}
				s.log(b)
				select {
				case <-time.After(200 * time.Millisecond):
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		wg.Wait()
		client.CloseIdleConnections()
		if docker != nil {
			docker.client.CloseIdleConnections()
		}
		close(s.Data)
		close(s.Logs)
		close(s.Done)
	}()
	return s
}
