package model

import (
	"cmp"
	"slices"
	"time"
)

// Parents records one shortest path per reachable vertex. A visited map
// prevents cycles and diamonds from multiplying the evidence for a node.
func Parents(edges map[string][]string, root string) map[string]string {
	parent := map[string]string{root: ""}
	queue := []string{root}
	for head := 0; head < len(queue); head++ {
		current := queue[head]
		for _, next := range edges[current] {
			if _, seen := parent[next]; seen {
				continue
			}
			parent[next] = current
			queue = append(queue, next)
		}
	}
	return parent
}

func path(parent map[string]string, name string) []string {
	var out []string
	for name != "" {
		out = append(out, name)
		name = parent[name]
	}
	slices.Reverse(out)
	return out
}

// Candidate is an inspection priority, never a probability. Only evidence
// present before (or at) the symptom is eligible. Later events can appear
// in the timeline but must not promote a candidate.
type Candidate struct {
	Source             string
	Path               []string
	First              time.Time
	Signals            int
	HasCheck, HasError bool
}

func (t Timeline) Rank(i Incident) []Candidate {
	parents := Parents(t.Depends, i.Source)
	candidates := map[string]*Candidate{}
	for _, v := range i.Evidence {
		if v.At.After(i.At) || v.Source == i.Source || v.Source == "host" {
			continue
		}
		if _, ok := parents[v.Source]; !ok {
			continue
		}
		c := candidates[v.Source]
		if c == nil {
			c = &Candidate{Source: v.Source, Path: path(parents, v.Source), First: v.At}
			candidates[v.Source] = c
		}
		c.Signals++
		c.HasCheck = c.HasCheck || v.CheckState == Down || v.CheckState == Slow
		c.HasError = c.HasError || v.Level == Error
	}
	out := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		if a.HasCheck != b.HasCheck {
			if a.HasCheck {
				return -1
			}
			return 1
		}
		if d := a.First.Compare(b.First); d != 0 {
			return d
		}
		if a.HasError != b.HasError {
			if a.HasError {
				return -1
			}
			return 1
		}
		if a.Signals != b.Signals {
			return cmp.Compare(b.Signals, a.Signals)
		}
		return cmp.Compare(a.Source, b.Source)
	})
	return out
}
