// Package engine owns all mutable monitoring state. Only the consumer of
// collector batches calls Apply, Tick and Snapshot. The UI never polls a service.
package engine

import (
	"slices"
	"strings"
	"time"

	"pulsedash/internal/model"
)

const Horizon = 60 * time.Second
const MaxEvents = 4096
const MaxIncidents = 64

type ring[T any] struct {
	slots    []T
	first, n int
}

func newRing[T any](n int) ring[T] { return ring[T]{slots: make([]T, n)} }
func (r *ring[T]) at(i int) *T     { return &r.slots[(r.first+i)%len(r.slots)] }
func (r *ring[T]) pop()            { var zero T; *r.at(0) = zero; r.first = (r.first + 1) % len(r.slots); r.n-- }
func (r *ring[T]) add(v T) bool {
	lost := r.n == len(r.slots)
	if lost {
		r.pop()
	}
	*r.at(r.n) = v
	r.n++
	return lost
}
func (r *ring[T]) copy() []T {
	out := make([]T, r.n)
	n := copy(out, r.slots[r.first:])
	copy(out[n:], r.slots[:r.n-n])
	return out
}

type Engine struct {
	baselines map[string]*baseline
	latest    map[string]model.Reading
	depends   map[string][]string
	frames    ring[model.Frame]
	events    ring[model.Event]
	incidents ring[model.Incident]
	dropped   uint64
}

func New(deps map[string][]string) *Engine {
	return &Engine{baselines: make(map[string]*baseline), latest: make(map[string]model.Reading), depends: deps, frames: newRing[model.Frame](128), events: newRing[model.Event](MaxEvents), incidents: newRing[model.Incident](MaxIncidents)}
}

func (e *Engine) expire(at time.Time) {
	cutoff := at.Add(-Horizon)
	for e.frames.n > 0 && e.frames.at(0).At.Before(cutoff) {
		e.frames.pop()
	}
	for e.events.n > 0 && e.events.at(0).At.Before(cutoff) {
		e.events.pop()
	}
	for e.incidents.n > 0 && e.incidents.at(0).At.Before(cutoff) {
		e.incidents.pop()
	}
}

func (e *Engine) Apply(b model.Batch, at time.Time) {
	e.expire(at)
	e.dropped += b.Dropped
	if b.Docker {
		current := make(map[string]bool)
		for _, r := range b.Readings {
			current[r.Name] = true
		}
		for k, prev := range e.latest {
			if prev.Kind == "docker" && !current[k] {
				delete(e.latest, k)
				if k != "docker" {
					e.event(model.Event{At: at, Source: k, Level: model.Warn, Message: "Container left the observed inventory"})
				}
			}
		}
	}
	for _, v := range b.Events {
		v.At = at
		e.event(v)
	}
	for _, r := range b.Readings {
		old, exists := e.latest[r.Name]
		if r.At.IsZero() {
			r.At = at
		}
		if r.Web != nil {
			b := e.baselines[r.Name]
			if b == nil {
				b = &baseline{}
				e.baselines[r.Name] = b
			}
			b.observe(&r)
			if r.Web.CertDays != nil && *r.Web.CertDays <= 14 && (old.Web == nil || old.Web.CertDays == nil || *old.Web.CertDays > 14) {
				e.event(model.Event{At: at, Source: r.Name, Level: model.Warn, CheckState: "certificate", Message: "TLS certificate expires within 14 days"})
			}
		}
		e.latest[r.Name] = r
		if exists && old.State == r.State && (r.Web == nil || old.Web == nil || (r.Web.Status == old.Web.Status && r.Web.Result == old.Web.Result)) {
			continue
		}
		level := model.Info
		switch r.State {
		case model.Slow, model.Unknown, model.Denied, model.Limited, model.Rejected:
			level = model.Warn
		case model.Down:
			level = model.Error
		}
		if r.State == model.OK {
			for i := e.incidents.n - 1; i >= 0; i-- {
				inc := e.incidents.at(i)
				if inc.Source == r.Name && inc.Recovered.IsZero() {
					inc.Recovered = at
				}
			}
		}
		if r.Kind != "file" && (r.Kind != "system" || r.State == model.Slow || old.State == model.Slow) {
			msg := strings.ToUpper(r.State) + " · " + r.Detail
			if exists && r.State == model.OK && old.State != model.Unknown && !model.Restricted(old.State) {
				msg = "Recovered · " + r.Detail
			}
			e.event(model.Event{At: at, CheckState: r.State, Level: level, Source: r.Name, Message: msg})
		}
		if old.State != r.State && r.Kind != "system" && r.Kind != "file" && (r.State == model.Down || (r.State == model.Slow && old.State != model.Down)) {
			e.trigger(at, r)
		}
	}
}

func (e *Engine) Tick(at time.Time) {
	e.expire(at)
	f := model.Frame{At: at, Dropped: e.dropped, Readings: make([]model.Reading, 0, len(e.latest))}
	for _, r := range e.latest {
		if r.ValidFor > 0 && at.Sub(r.At) > r.ValidFor {
			r.State = model.Unknown
			r.Detail = "Stale · awaiting a fresh sample"
			// History should show an absence of observations, never a fresh zero.
			r.Host = nil
			r.Container = nil
			r.DB = nil
			r.Web = nil
			r.Latency = -1
		}
		f.Readings = append(f.Readings, r)
	}
	slices.SortFunc(f.Readings, func(a, b model.Reading) int { return strings.Compare(a.Name, b.Name) })
	e.frames.add(f)
}

func (e *Engine) Snapshot() model.Timeline {
	t := model.Timeline{Depends: e.depends, Frames: e.frames.copy(), Events: e.events.copy(), Incidents: e.incidents.copy()}
	// Only evidence can still change in-place. Frames and sensor payloads are immutable.
	for i := range t.Incidents {
		t.Incidents[i].Evidence = slices.Clone(t.Incidents[i].Evidence)
	}
	return t
}
