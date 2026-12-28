package model

import (
	"testing"
	"time"
)

func TestSeparateEpisodes(t *testing.T) {
	at := time.Unix(500, 0)
	a := Incident{At: at, Source: "api", Recovered: at.Add(time.Second)}
	b := Incident{At: at.Add(2 * time.Second), Source: "api"}
	in := Timeline{Incidents: []Incident{a, b}}
	if len(in.Grouped().Incidents) != 2 {
		t.Fatal("a fresh failure after recovery must remain visible")
	}
}
func TestNoFutureEvidence(t *testing.T) {
	t0 := time.Unix(500, 0)
	x := Timeline{Incidents: []Incident{{At: t0, Source: "site", Evidence: []Event{{At: t0.Add(time.Second), Source: "db"}}}}}
	if len(x.Through(t0).Incidents[0].Evidence) > 0 || len(x.Incidents[0].Evidence) != 1 {
		t.Error("cursor leaked a later event or mutated data")
	}
}
