package classic

import (
	"encoding/json"
	"time"

	"pulsedash/internal/model"
)

// Local, pipe-friendly alerts. Compare fresh frames, not log text. No
// credentials, configuration, application messages or outbound notifications.
type stream struct {
	mode     string
	out      *json.Encoder
	previous map[string]status
	err      error
}

type status struct {
	State              string `json:"state"`
	HTTP               int    `json:"http_status,omitempty"`
	Result             string `json:"result,omitempty"`
	CertificateWarning bool   `json:"certificate_warning,omitempty"`
}

type alert struct {
	Mode     string    `json:"mode"`
	At       time.Time `json:"at"`
	Name     string    `json:"source"`
	Event    string    `json:"event"`
	Previous string    `json:"previous,omitempty"`
	status
}

func (s *stream) write(t model.Timeline) {
	if s.err != nil {
		return
	}
	f := t.Latest()
	current := make(map[string]status, len(f.Readings))
	for _, r := range f.Readings {
		now := status{State: r.State}
		if w := r.Web; w != nil {
			now.HTTP = w.Status
			now.Result = w.Result
			now.CertificateWarning = w.CertDays != nil && *w.CertDays <= 14
		}
		current[r.Name] = now
		old, seen := s.previous[r.Name]
		if seen && old == now {
			continue
		}
		event := "initial"
		switch {
		case model.Restricted(r.State):
			event = "restricted"
		case r.State == model.Down || r.State == model.Slow:
			event = "problem"
		case r.State == model.Unknown:
			event = "unknown"
		case old.State == model.Down || old.State == model.Slow:
			event = "recovered"
		case seen:
			event = "changed"
		}
		s.err = s.out.Encode(alert{Mode: s.mode, At: f.At, Name: r.Name, Event: event, Previous: old.State, status: now})
		if s.err != nil {
			return
		}
	}
	s.previous = current
}
