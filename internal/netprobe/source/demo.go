package source

import (
	"context"
	"math"
	"time"
)

// Demo is completely offline and uses the same cumulative-counter pipeline.
// Start with a pre-roll so Rewind is useful at the very first frame.
type Demo struct {
	Start  time.Time
	last   time.Time
	rx, tx uint64
}

func (*Demo) Info() Info   { return Info{Name: "Synthetic counters", Simulated: true} }
func (*Demo) Close() error { return nil }
func (d *Demo) Read(_ context.Context) Frame {
	if d.last.Before(d.Start) {
		return d.Sample(d.Start)
	}
	return d.Sample(time.Now())
}

func (d *Demo) Sample(at time.Time) Frame {
	t := at.Sub(d.Start).Seconds()
	dt := at.Sub(d.last).Seconds()
	if d.last.IsZero() || dt <= 0 {
		dt = 0
	}
	phase := math.Mod(t+48, 90)
	if phase < 0 {
		phase += 90
	}
	down := 2.6 + 1.4*math.Sin(t*.61) + .9*math.Sin(t*2.4)
	up := .8 + .35*math.Sin(t*.42)
	switch {
	case phase > 12 && phase < 34:
		down += 39 + 13*math.Sin(phase*.9) + 6*math.Cos(phase*3.1)
	case phase > 54 && phase < 68:
		up += 12 + 6*math.Sin(phase*1.4)
	case phase > 74 && phase < 81:
		down += 17 + 8*math.Sin(phase*1.7)
	}
	d.rx += uint64(down * 125000 * dt)
	d.tx += uint64(up * 125000 * dt)
	d.last = at
	return Frame{At: at, Links: []Link{
		{Name: "demo0", Index: 1, Up: true, Primary: true, RX: d.rx, TX: d.tx},
		{Name: "demo1", Index: 2, Up: true, RX: d.rx / 8, TX: d.tx / 4},
		{Name: "demo2", Index: 3},
	}}
}
