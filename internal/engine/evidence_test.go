package engine

import (
	"fmt"
	"testing"

	"pulsedash/internal/model"
)

func TestReserveEvidenceAcrossSources(t *testing.T) {
	e := New(map[string][]string{"site": {"api", "db", "recovered"}})
	e.Apply(read("db", model.Slow, true), at(1))
	e.Apply(read("recovered", model.Down, true), at(2))
	e.Apply(read("recovered", model.OK, true), at(3))
	for i := 0; i < 100; i++ {
		e.Apply(signal("api", model.Error, fmt.Sprint(i)), at(4))
	}
	e.Apply(read("site", model.Down, false), at(5))
	s := e.Snapshot()
	i := s.Incidents[len(s.Incidents)-1]
	priorities := s.Rank(i)
	if len(priorities) != 2 || priorities[0].Source != "db" || priorities[1].Source != "api" || len(i.Evidence) > 8 {
		t.Fatalf("%+v", priorities)
	}
}
