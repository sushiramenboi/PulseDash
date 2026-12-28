package stream

import (
	"fmt"
	"math"
	"testing"
	"time"

	"pulsedash/internal/netprobe/source"
)

var origin = time.Unix(1700000000, 0)

func counter(at time.Duration, in, out uint64) source.Frame {
	return source.Frame{At: origin.Add(at), Links: []source.Link{{Name: "en0", Index: 1, Up: true, RX: in, TX: out}}}
}

func TestRatesUseActualElapsedTime(t *testing.T) {
	m := New(time.Second, "")
	m.Add(counter(0, 1<<35, 1000))
	if m.Current().Latest.Valid() {
		t.Fatal("invented first interval")
	}
	m.Add(counter(500*time.Millisecond, (1<<35)+125000, 1000))
	p := m.Current().Latest
	if !p.Valid() || p.Down() != 2 || p.Up() != 0 {
		t.Fatalf("%+v", p)
	}
	m.Add(counter(2*time.Second, (1<<35)+250000, 251000))
	s := Analyze(m.Current().Window(nil, m.At, time.Minute))
	if s.RX != 250000 || s.TX != 250000 || s.AvgDown() != 1 || s.AvgUp() != 1 || s.PeakIn.Down() != 2 {
		t.Fatalf("%+v", s)
	}
	if got := Analyze(m.Current().Window(nil, m.At, time.Second)); got.Count != 0 {
		t.Fatal("attributed partial interval")
	}
}

func TestDiscontinuitiesAndRecovery(t *testing.T) {
	cases := map[string]func(*source.Frame){
		"Counter reset":         func(f *source.Frame) { f.Links[0].RX = 1 },
		"Interface replaced":    func(f *source.Frame) { f.Links[0].Index++ },
		"Interface down":        func(f *source.Frame) { f.Links[0].Up = false },
		"Interface missing":     func(f *source.Frame) { f.Links = nil },
		"Sampling gap":          func(f *source.Frame) { f.Missed = 4 },
		"Collector unavailable": func(f *source.Frame) { f.Err = source.ErrUnavailable },
	}
	for want, change := range cases {
		t.Run(want, func(t *testing.T) {
			m := New(time.Second, "en0")
			m.Add(counter(0, 1000, 2000))
			b := counter(time.Second, 2000, 3000)
			change(&b)
			m.Add(b)
			if got := m.Current().Latest; got.Valid() || got.Missing != want {
				t.Fatal(got)
			}
			if m.Missed != b.Missed {
				t.Fatal("missed frames unreported")
			}
			m.Add(counter(2*time.Second, 5000, 6000))
			m.Add(counter(3*time.Second, 6000, 6000))
			if p := m.Current().Latest; !p.Valid() || p.RX != 1000 || p.TX != 0 {
				t.Fatal(p)
			}
		})
	}
}

func TestDuplicateAndDelayedReadings(t *testing.T) {
	m := New(time.Second, "")
	m.Add(counter(0, 100, 100))
	m.Add(counter(time.Second, 300, 100))
	m.Add(counter(time.Second, 999, 999))
	m.Add(counter(500*time.Millisecond, 200, 300))
	if m.OutOfOrder != 2 || m.Current().Latest.RX != 200 {
		t.Fatal("accepted a duplicate")
	}
	m.Add(counter(time.Minute, 10000, 15000))
	if m.Current().Latest.Valid() {
		t.Fatal("gap became a spike")
	}
}

func TestRewindWrapsAndHidesLaterObservations(t *testing.T) {
	m := New(250*time.Millisecond, "")
	for i := 0; i <= 16000; i++ {
		m.Add(counter(time.Duration(i)*250*time.Millisecond, uint64(i)*300, 0))
	}
	track := m.Current()
	ref := track.Window(nil, m.At, History)
	if len(ref) != 3600 || ref[0].At != m.At.Add(-History+250*time.Millisecond) {
		t.Fatalf("history %d", len(ref))
	}
	end := m.At.Add(-time.Minute)
	old := track.Window(nil, end, 5*time.Minute)
	if len(old) != 1200 || old[len(old)-1].At != end || Analyze(old).RX != 360000 {
		t.Fatal("incorrect rewind")
	}
	if len(track.Window(nil, m.At.Add(-History), History)) != 0 {
		t.Fatal("expired reading retained")
	}
}

func TestNeverSumVirtualAndPhysical(t *testing.T) {
	m := New(time.Second, "")
	for i := 0; i < 3; i++ {
		f := counter(time.Duration(i)*time.Second, uint64(i)*1000, 0)
		f.Links = append(f.Links, source.Link{Name: "utun0", Index: 2, Up: true, RX: uint64(i) * 900})
		m.Add(f)
	}
	if Analyze(m.Current().Window(nil, m.At, History)).RX != 2000 {
		t.Fatal("duplicate bandwidth")
	}
	if !m.Select("utun0") || Analyze(m.Current().Window(nil, m.At, History)).RX != 1800 {
		t.Fatal("wrong source")
	}
	m.Add(counter(3*time.Second, 4000, 100))
	if m.Selected != "utun0" || m.Current().Latest.Valid() {
		t.Fatal("silently switched links")
	}
}

func TestBoundedTracksWithExplicitInterface(t *testing.T) {
	f := source.Frame{At: origin}
	for i := 0; i < 64; i++ {
		f.Links = append(f.Links, source.Link{Name: fmt.Sprint("if", i), Up: true})
	}
	m := New(time.Second, "if63")
	m.Add(f)
	if m.Current() == nil || len(m.Tracks) != MaxLinks || m.Omitted != 64-MaxLinks {
		t.Fatal("unbounded or untracked selection")
	}
}

func TestDetectorWarmupThresholdCooldown(t *testing.T) {
	var d detector
	feed := func(i int, mbps float64) Point {
		p := Point{At: origin.Add(time.Duration(i) * 500 * time.Millisecond), Span: 500 * time.Millisecond, RX: uint64(mbps * 62500)}
		d.observe(&p)
		return p
	}
	for i := 0; i < 60; i++ {
		if feed(i, 1).Alert != "" {
			t.Fatal("warmup")
		}
	}
	if feed(60, 20).Alert != "" {
		t.Fatal("transient spike")
	}
	if p := feed(61, 20); p.Alert != "Download rise" || p.Baseline <= 0 || p.Baseline >= 20 {
		t.Fatal(p)
	}
	if feed(62, 20).Alert != "" {
		t.Fatal("repeated alert")
	}
	d.observe(&Point{Missing: "Counter reset"})
	if d.warm != 0 || feed(63, 50).Alert != "" {
		t.Fatal("reset failed")
	}
}

func TestGraphDistinguishesMissingFromZero(t *testing.T) {
	pts := []Point{{At: origin.Add(time.Second), Span: time.Second, RX: 125000}, {At: origin.Add(2 * time.Second), Missing: "Counter reset"}, {At: origin.Add(3 * time.Second), Span: time.Second}}
	bars := Plot(pts, origin.Add(3*time.Second), 3*time.Second, 3, false)
	if len(bars) != 3 || math.Abs(bars[0]-1) > 1e-9 || bars[1] != -1 || bars[2] != 0 {
		t.Fatal(bars)
	}
}

func BenchmarkMonitor24(b *testing.B) {
	m := New(500*time.Millisecond, "")
	f := source.Frame{}
	for i := 0; i < 24; i++ {
		f.Links = append(f.Links, source.Link{Name: fmt.Sprint("en", i), Index: i + 1, Up: true})
	}
	f.At = origin
	m.Add(f)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.At = f.At.Add(m.Period)
		f.Links[0].RX += 1000
		m.Add(f)
	}
}
func BenchmarkRewind15m(b *testing.B) {
	m := New(250*time.Millisecond, "")
	for i := 0; i <= 3600; i++ {
		m.Add(counter(time.Duration(i)*250*time.Millisecond, uint64(i)*125000, 10))
	}
	buf := m.Current().Window(nil, m.At, History)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf = m.Current().Window(buf, m.At, History)
		if Analyze(buf).Count != 3600 {
			b.FailNow()
		}
	}
}
