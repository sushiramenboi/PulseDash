package engine

import (
	"fmt"
	"math"
	"slices"

	"pulsedash/internal/model"
)

// A baseline belongs to one configured endpoint and one monitoring run.
// The current request is evaluated before insertion. Consecutive positive
// outliers can promote a fast-by-absolute-standards endpoint to SLOW.
const minimumSamples = 12

type baseline struct {
	samples         [60]float64
	n, next, streak int
}

func (b *baseline) observe(r *model.Reading) {
	w := *r.Web
	r.Web = &w
	w.Samples = b.n
	if r.State != model.OK && r.State != model.Slow {
		b.streak = 0
		return
	}
	if b.n >= minimumSamples {
		values := b.samples
		slices.Sort(values[:b.n])
		median := values[b.n/2]
		for i, v := range values[:b.n] {
			values[i] = math.Abs(v - median)
		}
		slices.Sort(values[:b.n])
		mad := values[b.n/2]
		w.Median = median
		w.Threshold = median + max(50., median, 6*mad)
		if r.Latency > w.Threshold {
			b.streak++
			w.Anomaly = b.streak >= 2
			if w.Anomaly && r.State == model.OK {
				r.State = model.Slow
				r.Detail += fmt.Sprintf(" · %.0f ms vs %.0f ms baseline", r.Latency, median)
			}
		} else {
			b.streak = 0
		}
	}
	b.samples[b.next] = r.Latency
	b.next = (b.next + 1) % len(b.samples)
	b.n = min(b.n+1, len(b.samples))
}
