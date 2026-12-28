package demo

import (
	"pulsedash/internal/model"
	"testing"
	"time"
)

func TestIncidentReplay(t *testing.T) {
	now := time.Unix(200, 0)
	d := New(now)
	snap := d.Engine.Snapshot()
	if len(snap.Frames) != 121 || len(snap.Grouped().Incidents) != 1 {
		t.Fatal("expected one linked incident and 60s history")
	}
	inc := snap.Grouped().Incidents[0]
	if inc.Source != "demo-shop" || len(inc.Evidence) == 0 || inc.Evidence[0].Source != "postgres" {
		t.Fatalf("unhelpful incident %+v", inc)
	}
	if ranked := snap.Rank(inc); len(ranked) == 0 || ranked[0].Source != "postgres" {
		t.Fatalf("missing original slow check %+v", ranked)
	}
	before := snap.Through(now.Add(-12 * time.Second))
	if len(before.Incidents) != 0 {
		t.Fatal("unrelated prior incident in the demo")
	}
	for i := 1; i <= 24; i++ {
		d.Next(now.Add(time.Duration(i) * Step))
	}
	r, _ := d.Engine.Snapshot().Latest().Find("demo-shop")
	if r.State != model.OK {
		t.Error("site failed to recover")
	}
	r, _ = snap.Latest().Find("demo-shop")
	if r.State != model.Down {
		t.Error("snapshot was mutated")
	}
}
