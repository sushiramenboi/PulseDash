// Package host translates platform counters into comparable interval rates.
package host

import (
	"fmt"
	"pulsedash/internal/model"
	"strings"
	"time"
)

type raw struct {
	busy, total, rx, tx, read, write uint64
	netOK, ioOK                      bool
	host                             model.Host
}
type Sampler struct {
	prev raw
	at   time.Time
}

func rate(ok bool, start, end uint64, dt float64) float64 {
	if !ok || dt <= 0 || end < start {
		return -1
	}
	return float64(end-start) / dt
}

func (s *Sampler) Sample() model.Reading {
	cur := counters()
	now := time.Now()
	return s.measure(cur, now)
}

func (s *Sampler) measure(cur raw, now time.Time) model.Reading {
	p := s.prev
	h := cur.host
	dt := now.Sub(s.at).Seconds()
	h.CPU = -1
	if !s.at.IsZero() && p.total > 0 && cur.total > p.total && cur.busy >= p.busy {
		h.CPU = min(100., 100*float64(cur.busy-p.busy)/float64(cur.total-p.total))
	}
	h.Receive = rate(p.netOK && cur.netOK, p.rx, cur.rx, dt)
	h.Send = rate(p.netOK && cur.netOK, p.tx, cur.tx, dt)
	h.Read = rate(p.ioOK && cur.ioOK, p.read, cur.read, dt)
	h.Write = rate(p.ioOK && cur.ioOK, p.write, cur.write, dt)
	s.prev, s.at = cur, now
	return Reading(h, now)
}

func Reading(h model.Host, at time.Time) model.Reading {
	r := model.Reading{Name: "host", Kind: "system", State: model.OK, At: at, Local: true, Host: &h, Detail: "Within resource limits"}
	var alerts []string
	if h.CPU >= 85 {
		alerts = append(alerts, fmt.Sprintf("CPU %.0f%%", h.CPU))
	}
	if v := model.Percent(h.MemoryUsed, h.MemoryTotal); v >= 90 {
		alerts = append(alerts, fmt.Sprintf("RAM %.0f%%", v))
	}
	if v := model.Percent(h.DiskUsed, h.DiskTotal); v >= 95 {
		alerts = append(alerts, fmt.Sprintf("disk %.0f%%", v))
	}
	if len(alerts) > 0 {
		r.State = model.Slow
		r.Detail = "High " + strings.Join(alerts, ", ")
	} else if h.MemoryTotal == 0 || h.DiskTotal == 0 || h.CPU < 0 {
		r.State = model.Unknown
		r.Detail = "Collecting or missing host counters"
	}
	return r
}
