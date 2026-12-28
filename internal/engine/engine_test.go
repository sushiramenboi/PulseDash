package engine

import (
	"fmt"
	"testing"
	"time"

	"pulsedash/internal/model"
)

var zero = time.Unix(100000, 0)

func at(i int) time.Time { return zero.Add(time.Duration(i) * time.Second) }
func signal(source, level, msg string) model.Batch {
	return model.Batch{Events: []model.Event{{Source: source, Level: level, Message: msg}}}
}
func read(name, state string, local bool) model.Batch {
	return model.Batch{Readings: []model.Reading{{Name: name, State: state, Kind: "web", Local: local, Detail: state}}}
}

func TestRingWrapAndExpiry(t *testing.T) {
	e := New(nil)
	for i := 0; i < 500; i++ {
		e.Tick(zero.Add(time.Duration(i) * 500 * time.Millisecond))
	}
	x := e.Snapshot()
	if len(x.Frames) != 121 || x.Latest().At.Sub(x.Frames[0].At) != Horizon {
		t.Fatalf("wrong horizon %d", len(x.Frames))
	}
	for i := 1; i < len(x.Frames); i++ {
		if !x.Frames[i].At.After(x.Frames[i-1].At) {
			t.Fatal("out of order")
		}
	}
	for i := 0; i < MaxEvents+20; i++ {
		e.Apply(signal("api", model.Info, fmt.Sprint(i)), at(251))
	}
	e.Tick(at(251))
	y := e.Snapshot()
	if y.Latest().Dropped != 20 || len(y.Events) != MaxEvents || y.Events[0].Message != "20" {
		t.Fatal("wrong overflow handling")
	}
	e.Tick(at(350))
	if len(e.Snapshot().Events) > 0 || len(e.Snapshot().Frames) != 1 {
		t.Fatal("expired records remain")
	}
	if x.Latest().At != zero.Add(249500*time.Millisecond) || len(x.Events) != 0 {
		t.Fatal("pinned snapshot changed")
	}
}

func TestEvidenceScopeAndCausality(t *testing.T) {
	e := New(map[string][]string{"web": {"api"}, "api": {"db"}, "db": {"api"}})
	e.Apply(signal("db", model.Error, "old"), at(0))
	e.Apply(signal("host", model.Warn, "CPU"), at(20))
	e.Apply(signal("db", model.Warn, "wait"), at(21))
	e.Apply(signal("db", model.Warn, "wait"), at(22))
	e.Apply(signal("other", model.Error, "unrelated"), at(23))
	e.Tick(at(23))
	e.Apply(read("web", model.Down, false), at(24))
	e.Tick(at(24))
	past := e.Snapshot()
	e.Apply(read("web", model.Down, false), at(25))
	e.Apply(signal("api", model.Error, "late"), at(26))
	e.Apply(signal("api", model.Error, "too late"), at(30))
	e.Apply(read("web", model.OK, false), at(31))
	e.Tick(at(31))
	now := e.Snapshot()
	if len(now.Incidents) != 1 || len(now.Incidents[0].Evidence) != 2 || now.Incidents[0].Recovered != at(31) {
		t.Fatalf("wrong evidence %+v", now.Incidents)
	}
	if len(past.Incidents[0].Evidence) != 1 || past.Incidents[0].Evidence[0].Message != "wait" || !past.Incidents[0].Recovered.IsZero() {
		t.Fatal("snapshot changed")
	}
	then := now.Through(at(24))
	if len(then.Incidents[0].Evidence) != 1 || !then.Incidents[0].Recovered.IsZero() || len(now.Through(at(23)).Incidents) != 0 {
		t.Fatal("future data leaked")
	}
}

func TestDependencyGroupingAndHost(t *testing.T) {
	e := New(map[string][]string{"api": {"db"}, "web": {"api"}})
	e.Apply(signal("host", model.Warn, "CPU"), at(1))
	e.Apply(read("db", model.Slow, true), at(2))
	e.Apply(read("unrelated", model.Down, true), at(3))
	e.Apply(read("api", model.Down, true), at(4))
	e.Apply(read("web", model.Down, false), at(5))
	e.Tick(at(5))
	s := e.Snapshot()
	if len(s.Incidents[0].Evidence) != 1 || s.Incidents[0].Evidence[0].Source != "host" {
		t.Error("local host signal missing")
	}
	x := s.Grouped().Incidents
	if len(x) != 2 || x[0].Source != "unrelated" || x[1].Source != "web" || len(x[1].Related) != 2 {
		t.Fatalf("bad grouping %+v", x)
	}
	if s.Through(at(2)).Grouped().Incidents[0].Source != "db" {
		t.Fatal("future group at historical cursor")
	}
}

func TestDockerInventoryRemoved(t *testing.T) {
	e := New(nil)
	e.Apply(model.Batch{Docker: true, Readings: []model.Reading{{Name: "docker/a", Kind: "docker", State: model.OK}}}, at(0))
	e.Apply(model.Batch{Docker: true}, at(2))
	e.Tick(at(2))
	if _, found := e.Snapshot().Latest().Find("docker/a"); found {
		t.Error("stale container")
	}
}

func BenchmarkIngest(b *testing.B) {
	e := New(nil)
	data := signal("api", model.Info, "request complete")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Apply(data, zero.Add(time.Duration(i)*time.Microsecond))
	}
}

func TestStale(t *testing.T) {
	e := New(nil)
	batch := read("api", model.OK, true)
	batch.Readings[0].ValidFor = 2 * time.Second
	batch.Readings[0].Web = &model.Web{Status: 200}
	e.Apply(batch, zero)
	e.Tick(at(1))
	e.Tick(at(3))
	f := e.Snapshot().Frames
	if f[0].Readings[0].State != model.OK || f[1].Readings[0].State != model.Unknown || f[1].Readings[0].Web != nil {
		t.Error("old reading displayed as fresh")
	}
}
