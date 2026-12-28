package history

import (
	"cmp"
	"slices"
	"time"

	"pulsedash/internal/model"
)

// A reading's timestamp comes from its collector. A frame timestamp is when
// the dashboard used it. Only the former counts toward sample statistics.
type Summary struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Checks     int      `json:"checks"`
	OK         int      `json:"ok"`
	Slow       int      `json:"slow"`
	Down       int      `json:"down"`
	Restricted int      `json:"restricted"`
	Unknown    int      `json:"unknown"`
	AverageMS  *float64 `json:"mean_latency_ms,omitempty"`
	PeakMS     *float64 `json:"max_latency_ms,omitempty"`
	Anomalies  int      `json:"anomalies"`
	last       time.Time
}

type Report struct {
	Mode     string     `json:"mode"`
	From     time.Time  `json:"from"`
	To       time.Time  `json:"to"`
	Services []*Summary `json:"services"`
}

func (s *Summary) add(r model.Reading) {
	if !r.At.After(s.last) {
		return
	}
	s.last = r.At
	s.Checks++
	switch r.State {
	case model.Down:
		s.Down++
	case model.Denied, model.Limited, model.Rejected:
		s.Restricted++
	case model.Unknown:
		s.Unknown++
	case model.OK, model.Slow:
		if r.State == model.OK {
			s.OK++
		} else {
			s.Slow++
		}
		if r.Web != nil && r.Web.Anomaly {
			s.Anomalies++
		}
		if r.Web != nil || r.DB != nil {
			if s.AverageMS == nil {
				s.AverageMS = new(float64)
				s.PeakMS = new(float64)
			}
			*s.AverageMS += (r.Latency - *s.AverageMS) / float64(s.OK+s.Slow)
			*s.PeakMS = max(*s.PeakMS, r.Latency)
		}
	}
}

// ReportFile streams one checkpoint at a time. Both repeated frames and
// overlapping saved windows are deduplicated by source and observation time.
func ReportFile(path string) (Report, error) {
	var out Report
	db, err := open(path, false)
	if err != nil {
		return out, err
	}
	defer db.Close()
	windows, err := db.list()
	if err != nil || len(windows) == 0 {
		return out, errInvalid
	}
	byName := map[string]*Summary{}
	out.Mode = windows[0].Mode
	for i := len(windows) - 1; i >= 0; i-- {
		header, data, err := db.load(windows[i].ID)
		if err != nil || header.Mode != out.Mode {
			return Report{}, errInvalid
		}
		t, err := decode(data)
		if err != nil {
			return Report{}, err
		}
		for _, f := range t.Frames {
			if !f.At.After(out.To) {
				continue
			}
			if out.From.IsZero() {
				out.From = f.At
			}
			out.To = f.At
			for _, r := range f.Readings {
				s := byName[r.Name]
				if s == nil {
					s = &Summary{Name: r.Name, Kind: r.Kind}
					byName[r.Name] = s
					out.Services = append(out.Services, s)
				}
				s.add(r)
			}
		}
	}
	slices.SortFunc(out.Services, func(a, b *Summary) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}
