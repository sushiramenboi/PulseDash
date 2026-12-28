// Package stream turns cumulative counters into bounded, time-stamped
// intervals. One owner updates the monitor and reads its snapshots.
package stream

import (
	"math"
	"time"

	"pulsedash/internal/netprobe/source"
)

const History = 15 * time.Minute
const MaxLinks = 32

type Point struct {
	At       time.Time
	Span     time.Duration
	RX, TX   uint64
	Errors   uint64
	Missing  string
	Alert    string
	Baseline float64
}

func (p Point) Valid() bool   { return p.Span > 0 && p.Missing == "" }
func (p Point) Down() float64 { return rate(p.RX, p.Span) }
func (p Point) Up() float64   { return rate(p.TX, p.Span) }
func rate(bytes uint64, span time.Duration) float64 {
	if span <= 0 {
		return 0
	}
	return float64(bytes) * 8 / span.Seconds() / 1e6
}

// The ring stores complete intervals, not payloads or per-packet events.
// Both capacity and age are bounded. Rewind holds a timestamp, never a
// reference to a slot which a future write can replace.
type ring struct {
	buf      []Point
	start, n int
}

func (r *ring) at(i int) Point { return r.buf[(r.start+i)%len(r.buf)] }
func (r *ring) add(p Point) {
	for r.n > 0 && (r.n == len(r.buf) || p.At.Sub(r.at(0).At) >= History) {
		r.start = (r.start + 1) % len(r.buf)
		r.n--
	}
	r.buf[(r.start+r.n)%len(r.buf)] = p
	r.n++
}

type Track struct {
	Link     source.Link
	Latest   Point
	last     source.Link
	haveLast bool
	history  ring
	detector detector
}

// Window returns only fully observed intervals at or before the cursor.
// No prorated estimates and no look-ahead into the live data.
func (t *Track) Window(dst []Point, end time.Time, d time.Duration) []Point {
	dst = dst[:0]
	r := &t.history
	cutoff := end.Add(-d)
	if r.n == 0 && !t.Latest.At.After(end) && t.Latest.At.After(cutoff) {
		return append(dst, t.Latest)
	}
	for i := r.n - 1; i >= 0; i-- {
		p := r.at(i)
		if p.At.After(end) {
			continue
		}
		if !p.At.After(cutoff) {
			break
		}
		if p.At.Add(-p.Span).Before(cutoff) {
			continue
		}
		dst = append(dst, p)
	}
	for i, j := 0, len(dst)-1; i < j; i, j = i+1, j-1 {
		dst[i], dst[j] = dst[j], dst[i]
	}
	return dst
}
func (t *Track) Oldest() time.Time {
	if t.history.n == 0 {
		return t.Latest.At
	}
	return t.history.at(0).At
}
func (t *Track) record(p Point, period time.Duration) {
	if t.history.buf == nil && p.Missing == "Interface down" {
		t.Latest = p
		return
	}
	if t.history.buf == nil {
		t.history.buf = make([]Point, int(History/period)+8)
	}
	t.detector.observe(&p)
	t.Latest = p
	t.history.add(p)
}

// Monitor pins the first selected interface. If it disappears, the chart
// shows a gap instead of silently switching to an unrelated byte counter.
type Monitor struct {
	Period                      time.Duration
	At                          time.Time
	Selected                    string
	Links                       []source.Link
	Tracks                      map[string]*Track
	LastErr                     error
	Missed, OutOfOrder, Omitted int
}

func New(period time.Duration, preferred string) *Monitor {
	if period < 250*time.Millisecond || period > 2*time.Second {
		panic("invalid sample period")
	}
	return &Monitor{Period: period, Selected: preferred, Tracks: make(map[string]*Track)}
}
func (m *Monitor) Current() *Track { return m.Tracks[m.Selected] }
func (m *Monitor) Select(name string) bool {
	if m.Tracks[name] == nil {
		return false
	}
	m.Selected = name
	return true
}

func (m *Monitor) Add(f source.Frame) {
	if f.At.IsZero() || !m.At.IsZero() && !f.At.After(m.At) {
		m.OutOfOrder++
		return
	}
	elapsed := f.At.Sub(m.At)
	// On macOS the monotonic clock can pause during sleep. Clear the old
	// segment if wall time jumps so it cannot appear to be recent activity.
	clockJump := !m.At.IsZero() && math.Abs((f.At.Round(0).Sub(m.At.Round(0))-elapsed).Seconds()) > 2
	if clockJump {
		clear(m.Tracks)
	}
	m.At = f.At
	m.LastErr = f.Err
	m.Missed += f.Missed
	if f.Err == nil {
		m.Links = f.Links
		if m.Selected == "" {
			for _, v := range f.Links {
				if v.Up && !v.Loopback {
					m.Selected = v.Name
					break
				}
			}
		}
		m.Omitted = 0
		// Remove disappeared interfaces except the pinned one.
		for name := range m.Tracks {
			if name == m.Selected {
				continue
			}
			found := false
			for _, v := range f.Links {
				if v.Name == name {
					found = true
					break
				}
			}
			if !found {
				delete(m.Tracks, name)
			}
		}
		// Reserve one slot for an explicit choice even on very large hosts.
		if m.Selected != "" && m.Current() == nil {
			m.Tracks[m.Selected] = &Track{Link: source.Link{Name: m.Selected}}
		}
		for _, v := range f.Links {
			t := m.Tracks[v.Name]
			if t == nil {
				if len(m.Tracks) >= MaxLinks {
					m.Omitted++
					continue
				}
				t = &Track{}
				m.Tracks[v.Name] = t
			}
			t.Link = v
			p := Point{At: f.At}
			prev := t.last
			switch {
			case !v.Up:
				p.Missing = "Interface down"
			case clockJump:
				p.Missing = "Clock changed or Mac woke"
			case !t.haveLast:
				p.Missing = "Waiting for two readings"
			case v.Index != prev.Index:
				p.Missing = "Interface replaced"
			case elapsed > 3*m.Period || f.Missed > 0:
				p.Missing = "Sampling gap"
			case v.RX < prev.RX || v.TX < prev.TX || v.InErrors < prev.InErrors || v.OutErrors < prev.OutErrors:
				p.Missing = "Counter reset"
			default:
				p.Span = elapsed
				p.RX = v.RX - prev.RX
				p.TX = v.TX - prev.TX
				p.Errors = (v.InErrors - prev.InErrors) + (v.OutErrors - prev.OutErrors)
			}
			t.last = v
			t.haveLast = v.Up
			t.record(p, m.Period)
		}
	}
	for _, t := range m.Tracks {
		if t.Latest.At.Equal(f.At) {
			continue
		}
		reason := "Interface missing"
		if f.Err != nil {
			reason = "Collector unavailable"
		}
		t.haveLast = false
		t.record(Point{At: f.At, Missing: reason}, m.Period)
	}
}

// A short-term high-rate flag is descriptive, not a diagnosis. Require
// 30 seconds of data, a meaningful absolute rate and a sustained increase.
type detector struct {
	down, up   float64
	warm, high time.Duration
	kind       string
	alerted    time.Time
}

func (d *detector) observe(p *Point) {
	if !p.Valid() {
		*d = detector{}
		return
	}
	in, out := p.Down(), p.Up()
	kind := ""
	base := 0.0
	if d.warm >= 30*time.Second {
		if in > math.Max(5, 3*d.down) {
			kind = "Download rise"
			base = d.down
		}
		if out > math.Max(2, 3*d.up) && (kind == "" || out/math.Max(d.up, .01) > in/math.Max(d.down, .01)) {
			kind = "Upload rise"
			base = d.up
		}
	}
	if kind == "" || kind != d.kind {
		d.high = 0
		d.kind = kind
	}
	if kind != "" {
		d.high += p.Span
		if d.high >= time.Second && p.At.Sub(d.alerted) >= 30*time.Second {
			p.Alert = kind
			p.Baseline = base
			d.alerted = p.At
		}
	}
	alpha := 1 - math.Exp(-p.Span.Seconds()/20)
	if d.warm == 0 {
		alpha = 1
	}
	d.down += alpha * (in - d.down)
	d.up += alpha * (out - d.up)
	d.warm += p.Span
}

// Frozen copies bounded interface history only when a viewer presses Pause.
// Sampling continues on the original monitor.
func (m *Monitor) Frozen() *Monitor {
	out := *m
	out.Links = append([]source.Link(nil), m.Links...)
	out.Tracks = make(map[string]*Track, len(m.Tracks))
	for name, t := range m.Tracks {
		clone := *t
		clone.history.buf = append([]Point(nil), t.history.buf...)
		out.Tracks[name] = &clone
	}
	return &out
}
