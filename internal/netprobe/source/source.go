// Package source supplies read-only snapshots. It never resolves names or opens
// a network connection. A link's counters are cumulative, never rates.
package source

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

var ErrUnavailable = errors.New("interface counters unavailable")

type Link struct {
	Name                        string
	Index                       int
	Up, Loopback, Primary       bool
	RX, TX, InErrors, OutErrors uint64
}

type Frame struct {
	At     time.Time
	Links  []Link
	Err    error
	Missed int
}

type Info struct {
	Name      string
	Simulated bool
}

// Collectors own their resources. Read must be cancelable or a bounded local
// operation. Only the sampling goroutine calls Read and Close.
type Collector interface {
	Info() Info
	Read(context.Context) Frame
	Close() error
}

// Prefer the default route, never sum the tunnel, bridge and physical network.
// In the absence of routes, favor a running physical interface with activity.
func Rank(l Link) int {
	switch {
	case l.Loopback:
		return 6
	case !l.Up:
		return 5
	case l.Primary:
		return 0
	case strings.HasPrefix(l.Name, "en") || strings.HasPrefix(l.Name, "wl") || strings.HasPrefix(l.Name, "eth"):
		if l.RX > 0 || l.TX > 0 {
			return 1
		}
		return 2
	case l.RX > 0 || l.TX > 0:
		return 3
	default:
		return 4
	}
}

func Sort(links []Link) {
	slices.SortFunc(links, func(a, b Link) int {
		if d := Rank(a) - Rank(b); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
}

func ValidName(s string) bool {
	if len(s) == 0 || len(s) > 128 || s != strings.TrimSpace(s) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:-@ ()#", c)) {
			return false
		}
	}
	return true
}

// Stream isolates collection from rendering. When a reader falls behind,
// discard the new frame and account for the gap on the next delivery.
func Stream(ctx context.Context, c Collector, period time.Duration) <-chan Frame {
	ch := make(chan Frame, 8)
	go func() {
		defer close(ch)
		defer c.Close()
		tick := time.NewTicker(period)
		defer tick.Stop()
		missed := 0
		for {
			if ctx.Err() != nil {
				return
			}
			f := c.Read(ctx)
			f.Missed = missed
			select {
			case ch <- f:
				missed = 0
			case <-ctx.Done():
				return
			default:
				missed++
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}
