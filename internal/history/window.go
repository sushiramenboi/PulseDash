package history

import (
	"time"

	"pulsedash/internal/model"
)

// A check can appear in many consecutive frames. Store the immutable reading
// once per window and serialize the ordered references for each sample time.
type storedWindow struct {
	Depends      map[string][]string
	Observations []model.Reading
	Frames       []storedFrame
	Events       []model.Event
	Incidents    []model.Incident
}

type storedFrame struct {
	At       time.Time
	Dropped  uint64
	Readings []int
}

func pack(t model.Timeline) storedWindow {
	w := storedWindow{Depends: t.Depends, Events: private(t.Events)}
	for _, v := range t.Incidents {
		v.Evidence = private(v.Evidence)
		w.Incidents = append(w.Incidents, v)
	}
	seen := map[model.Reading]int{}
	for _, f := range t.Frames {
		x := storedFrame{At: f.At, Dropped: f.Dropped, Readings: make([]int, len(f.Readings))}
		for i, r := range f.Readings {
			id, ok := seen[r]
			if !ok {
				id = len(w.Observations)
				w.Observations = append(w.Observations, r)
				seen[r] = id
			}
			x.Readings[i] = id
		}
		w.Frames = append(w.Frames, x)
	}
	return w
}

func (w storedWindow) unpack() (model.Timeline, error) {
	if len(w.Frames) > 128 || len(w.Observations) > 128*180 {
		return model.Timeline{}, errInvalid
	}
	t := model.Timeline{Depends: w.Depends, Events: w.Events, Incidents: w.Incidents}
	for _, x := range w.Frames {
		if len(x.Readings) > 180 {
			return model.Timeline{}, errInvalid
		}
		f := model.Frame{At: x.At, Dropped: x.Dropped, Readings: make([]model.Reading, len(x.Readings))}
		for i, id := range x.Readings {
			if id < 0 || id >= len(w.Observations) {
				return model.Timeline{}, errInvalid
			}
			f.Readings[i] = w.Observations[id]
		}
		t.Frames = append(t.Frames, f)
	}
	if !validate(t) {
		return model.Timeline{}, errInvalid
	}
	return t, nil
}
