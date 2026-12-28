package engine

import (
	"pulsedash/internal/model"
	"testing"
)

func TestBaselineRequiresTwoSpikes(t *testing.T) {
	e := New(nil)
	sample := func(name, state string, i int, ms float64) model.Reading {
		w := &model.Web{Status: 200}
		r := model.Reading{Kind: "web", Name: name, State: state, Latency: ms, Web: w}
		e.Apply(model.Batch{Readings: []model.Reading{r}}, at(i))
		if w.Samples != 0 || w.Anomaly {
			t.Fatal("mutated collector's data")
		}
		return e.latest[name]
	}
	for i := 0; i < 12; i++ {
		sample("api", model.OK, i, 40)
		sample("web", model.OK, i, 400)
	}
	if r := sample("api", model.OK, 12, 390); r.Web.Threshold != 90 || r.State != model.OK {
		t.Fatal(r)
	}
	sample("api", model.Denied, 13, 50)
	if r := sample("api", model.OK, 14, 350); r.State != model.OK || r.Web.Samples != 13 {
		t.Fatal(r)
	}
	if r := sample("api", model.OK, 15, 370); !r.Web.Anomaly || r.State != model.Slow || r.Web.Median != 40 {
		t.Fatal(r)
	}
	if r := sample("web", model.OK, 15, 400); r.State != model.OK || r.Web.Median != 400 {
		t.Fatal("contaminated baseline", r)
	}
	if r := sample("api", model.OK, 16, 40); r.Web.Anomaly || r.State != model.OK {
		t.Fatal(r)
	}
	issues := e.Snapshot().Incidents
	if len(issues) != 1 || issues[0].Recovered != at(16) {
		t.Fatalf("%+v", issues)
	}
	for i := 17; i <= 95; i++ {
		sample("api", model.OK, i, 50)
	}
	if r := sample("api", model.OK, 96, 50); r.Web.Samples != 60 || r.Web.Median != 50 {
		t.Fatal(r)
	}
}

func TestRestrictedCheckDoesNotImplyOutage(t *testing.T) {
	e := New(map[string][]string{"site": {"api"}})
	for i, s := range []string{model.Denied, model.Limited, model.Rejected, model.Unknown} {
		e.Apply(read("api", s, false), at(i))
	}
	e.Apply(read("site", model.Down, false), at(5))
	issues := e.Snapshot().Incidents
	if len(issues) != 1 || len(issues[0].Evidence) != 0 {
		t.Fatalf("restricted checks attributed %+v", issues)
	}
}

func TestTLSNoticeOnce(t *testing.T) {
	e := New(nil)
	days := 9
	b := model.Batch{Readings: []model.Reading{{Name: "site", Kind: "web", State: model.OK, Web: &model.Web{Status: 200, CertDays: &days}}}}
	for i := 0; i < 3; i++ {
		e.Apply(b, at(i))
	}
	snap := e.Snapshot()
	if len(snap.Incidents) != 0 || len(snap.Events) != 2 || snap.Events[0].CheckState != "certificate" {
		t.Fatal(snap.Events)
	}
}
