package stream

import (
	"math"
	"time"
)

type Stats struct {
	RX, TX, Errors      uint64
	Covered             time.Duration
	Count, Gaps, Alerts int
	PeakIn, PeakOut     Point
}

func Analyze(points []Point) Stats {
	var s Stats
	for _, p := range points {
		if !p.Valid() {
			if p.Missing != "Waiting for two readings" {
				s.Gaps++
			}
			continue
		}
		s.Count++
		s.RX += p.RX
		s.TX += p.TX
		s.Errors += p.Errors
		s.Covered += p.Span
		if p.Alert != "" {
			s.Alerts++
		}
		if !s.PeakIn.Valid() || p.Down() > s.PeakIn.Down() {
			s.PeakIn = p
		}
		if !s.PeakOut.Valid() || p.Up() > s.PeakOut.Up() {
			s.PeakOut = p
		}
	}
	return s
}
func (s Stats) AvgDown() float64 { return rate(s.RX, s.Covered) }
func (s Stats) AvgUp() float64   { return rate(s.TX, s.Covered) }

// Maxima keep short bursts visible. A negative column is a data gap.
// Binning by timestamps preserves the horizontal scale during outages.
func Plot(points []Point, end time.Time, span time.Duration, width int, upload bool) []float64 {
	if width < 1 || span <= 0 {
		return nil
	}
	bars := make([]float64, width)
	for i := range bars {
		bars[i] = -1
	}
	for _, p := range points {
		age := end.Sub(p.At)
		if age < 0 || age >= span || !p.Valid() {
			continue
		}
		a := width - 1 - int(float64(age)/float64(span)*float64(width))
		b := width - int(math.Ceil(float64(age+p.Span)/float64(span)*float64(width)))
		value := p.Down()
		if upload {
			value = p.Up()
		}
		for j := max(0, b); j <= min(a, width-1); j++ {
			bars[j] = max(bars[j], value)
		}
	}
	return bars
}
