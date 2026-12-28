package engine

import (
	"slices"
	"time"

	"pulsedash/internal/model"
)

const before = 20 * time.Second
const after = 5 * time.Second

// An edge A -> B means A depends on B. Shared hosts are considered only
// when the failing check explicitly targets this machine.
func (e *Engine) related(source string) map[string]string {
	parents := model.Parents(e.depends, source)
	if e.latest[source].Local {
		parents["host"] = source
	}
	return parents
}

func (e *Engine) event(v model.Event) {
	if e.events.add(v) {
		e.dropped++
	}
	if !signalEligible(v) {
		return
	}
	// Accommodate slightly delayed observations without claiming a cause.
	for i := e.incidents.n - 1; i >= 0; i-- {
		inc := e.incidents.at(i)
		if v.At.Sub(inc.At) > after {
			break
		}
		if !inc.Recovered.IsZero() || len(inc.Evidence) >= 10 {
			continue
		}
		if _, ok := e.related(inc.Source)[v.Source]; ok {
			link(inc, v)
		}
	}
}

func signalEligible(v model.Event) bool {
	return (v.Level == model.Warn || v.Level == model.Error) && !model.Restricted(v.CheckState) && v.CheckState != model.Unknown && v.CheckState != "certificate"
}

func link(inc *model.Incident, v model.Event) {
	for _, x := range inc.Evidence {
		if x.Source == v.Source && x.Message == v.Message {
			return
		}
	}
	inc.Evidence = append(inc.Evidence, v)
}

func (e *Engine) trigger(at time.Time, r model.Reading) {
	inc := model.Incident{At: at, Source: r.Name, Symptom: r.Detail}
	nodes := e.related(r.Name)
	// Reserve room for each source before filling spare slots with logs.
	// A cleared dependency or a noisy peer should not obscure an earlier
	// failed check. Two additional slots are reserved for delayed evidence.
	type signal struct {
		event model.Event
		order int
	}
	chosen := map[string]signal{}
	extra := model.Incident{}
	cleared := map[string]bool{}
	for j := e.events.n - 2; j >= 0; j-- {
		v := *e.events.at(j)
		if at.Sub(v.At) > before {
			break
		}
		if _, ok := nodes[v.Source]; !ok || cleared[v.Source] {
			continue
		}
		if v.CheckState == model.OK {
			cleared[v.Source] = true
			continue
		}
		if !signalEligible(v) {
			continue
		}
		best, seen := chosen[v.Source]
		if !seen || v.CheckState != "" && best.event.CheckState == "" {
			chosen[v.Source] = signal{v, j}
		}
		if len(extra.Evidence) < 8 {
			link(&extra, v)
		}
	}
	picked := make([]signal, 0, len(chosen))
	for _, v := range chosen {
		picked = append(picked, v)
	}
	slices.SortFunc(picked, func(a, b signal) int {
		if (a.event.CheckState == "") != (b.event.CheckState == "") {
			if a.event.CheckState != "" {
				return -1
			}
			return 1
		}
		return b.order - a.order
	})
	for _, s := range picked[:min(len(picked), 8)] {
		link(&inc, s.event)
	}
	for _, v := range extra.Evidence {
		if len(inc.Evidence) >= 8 {
			break
		}
		link(&inc, v)
	}
	slices.SortStableFunc(inc.Evidence, func(a, b model.Event) int { return a.At.Compare(b.At) })
	if e.incidents.add(inc) {
		e.dropped++
	}
}
