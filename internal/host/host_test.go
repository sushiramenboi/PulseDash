package host

import (
	"pulsedash/internal/model"
	"testing"
	"time"
)

func TestCounterDeltas(t *testing.T) {
	s := new(Sampler)
	now := time.Unix(100, 0)
	a := raw{busy: 50, total: 100, rx: 150, tx: 120, netOK: true, host: model.Host{MemoryTotal: 100, DiskTotal: 100}}
	if r := s.measure(a, now); r.Host.CPU != -1 || r.Host.Receive != -1 {
		t.Fatal("first sample should have no rates")
	}
	b := a
	b.total += 40
	b.busy += 10
	b.rx += 500
	r := s.measure(b, now.Add(500*time.Millisecond))
	if r.Host.CPU != 25 || r.Host.Receive != 1000 || r.Host.Send != 0 {
		t.Fatalf("unexpected rates %+v", r.Host)
	}
	r = s.measure(a, now.Add(time.Second))
	if r.Host.CPU != -1 || r.Host.Receive != -1 {
		t.Error("reset treated as a spike")
	}
}
func TestHostThresholds(t *testing.T) {
	h := model.Host{CPU: 91, DiskUsed: 40, DiskTotal: 100, MemoryUsed: 72, MemoryTotal: 100}
	if Reading(h, time.Now()).State != model.Slow {
		t.Error("cpu spike missed")
	}
	h.CPU = 50
	h.DiskUsed = 96
	if Reading(h, time.Now()).State != model.Slow {
		t.Error("disk pressure missed")
	}
}
func BenchmarkSampleHost(b *testing.B) {
	var s Sampler
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s.Sample()
	}
}
