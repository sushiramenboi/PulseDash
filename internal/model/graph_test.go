package model

import (
	"slices"
	"testing"
	"time"
)

func TestRankConfoundersAndCycles(t *testing.T) {
	now := time.Now()
	tline := Timeline{Depends: map[string][]string{"web": {"b", "a", "db"}, "b": {"db"}, "db": {"web"}}}
	incident := Incident{Source: "web", At: now, Evidence: []Event{
		{Source: "a", At: now.Add(-time.Second), Level: Error},
		{Source: "b", At: now.Add(time.Second), Level: Error, CheckState: Down},
		{Source: "unrelated", At: now.Add(-time.Second), Level: Error},
		{Source: "host", At: now.Add(-time.Second), Level: Warn},
		{Source: "db", At: now, Level: Warn, CheckState: Slow},
	}}
	got := tline.Rank(incident)
	if len(got) != 2 || got[0].Source != "db" || !slices.Equal(got[0].Path, []string{"web", "db"}) || got[1].Source != "a" {
		t.Fatalf("%+v", got)
	}
}
