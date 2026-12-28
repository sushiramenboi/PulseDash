// Package history stores opt-in SQLite or portable recordings. A window is
// self-contained so retention never invalidates another window's replay.
package history

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"pulsedash/internal/config"
	"pulsedash/internal/engine"
	"pulsedash/internal/model"
)

const (
	maxRaw    = 24 << 20
	maxPacked = 8 << 20
	Period    = 30 * time.Second
)

var errInvalid = errors.New("invalid or unsupported PulseCLI recording")
var errWrite = errors.New("could not save local recording")
var errLarge = errors.New("snapshot exceeds recording size limit")

type Window struct {
	Start     time.Time `json:"start"`
	ID        int64     `json:"id"`
	At        time.Time `json:"end"`
	Mode      string    `json:"mode"`
	Frames    int       `json:"frames"`
	Incidents int       `json:"incidents"`
	Latest    string    `json:"latest,omitempty"`
}

type storage interface {
	put(Window, []byte, time.Time) error
	list() ([]Window, error)
	load(int64) (Window, []byte, error)
	Close()
}

type Recorder struct {
	db     storage
	mode   string
	retain time.Duration
	last   time.Time
}

func Create(path, mode string, retain time.Duration) (*Recorder, error) {
	if retain < time.Minute || retain > 7*24*time.Hour {
		return nil, errors.New("retention must be between 1m and 168h")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("choose a new writable recording filename, existing files are never overwritten")
	}
	if err = f.Close(); err != nil {
		return nil, errWrite
	}
	db, err := open(path, true)
	if err != nil {
		return nil, err
	}
	return &Recorder{db: db, mode: mode, retain: retain}, nil
}

func (r *Recorder) Close() {
	if r != nil {
		r.db.Close()
	}
}

func (r *Recorder) Save(t model.Timeline, force bool) error {
	if r == nil || len(t.Frames) == 0 {
		return nil
	}
	end := t.Latest().At
	if !end.After(r.last) || (!force && end.Sub(r.last) < Period) {
		return nil
	}
	raw, err := encode(t)
	if err != nil {
		return err
	}
	issues := t.Grouped().Incidents
	w := Window{Start: t.Frames[0].At, Mode: r.mode, At: end, Frames: len(t.Frames), Incidents: len(issues)}
	if len(issues) > 0 {
		w.Latest = issues[len(issues)-1].Source
	}
	if err = r.db.put(w, raw, end.Add(-r.retain)); err != nil {
		return err
	}
	r.last = end
	return nil
}

// Only PulseCLI's own check descriptions are retained. No raw application
// messages, paths, response bodies, secrets or connection configuration.
func private(events []model.Event) []model.Event {
	out := make([]model.Event, len(events))
	for i, v := range events {
		if v.CheckState == "" {
			v.Message = "[application message omitted]"
		}
		out[i] = v
	}
	return out
}

func encode(t model.Timeline) ([]byte, error) {
	raw, err := json.Marshal(pack(t))
	if err != nil {
		return nil, errWrite
	}
	if len(raw) > maxRaw {
		return nil, errLarge
	}
	var buf bytes.Buffer
	z, _ := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if _, err = z.Write(raw); err != nil {
		return nil, errWrite
	}
	if err = z.Close(); err != nil {
		return nil, errWrite
	}
	if buf.Len() > maxPacked {
		return nil, errLarge
	}
	return buf.Bytes(), nil
}

func List(path string) ([]Window, error) {
	db, err := open(path, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.list()
}

func Read(path string, id int64) (Window, model.Timeline, error) {
	var t model.Timeline
	db, err := open(path, false)
	if err != nil {
		return Window{}, t, err
	}
	defer db.Close()
	w, raw, err := db.load(id)
	if err != nil {
		return Window{}, t, err
	}
	t, err = decode(raw)
	if err != nil || t.Latest().At.UnixNano() != w.At.UnixNano() || w.Frames != len(t.Frames) || !t.Frames[0].At.Equal(w.Start) {
		return Window{}, model.Timeline{}, errInvalid
	}
	return w, t, nil
}

func safe(s string) bool {
	return len(s) <= 512 && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) < 0
}

func valid(w Window) bool {
	return w.ID > 0 && !w.Start.After(w.At) && w.At.Sub(w.Start) <= engine.Horizon && w.Frames >= 1 && w.Frames <= 128 && w.Incidents >= 0 && w.Incidents <= engine.MaxIncidents && safe(w.Latest) && (w.Mode == "live" || w.Mode == "demo" || w.Mode == "lab")
}

func decode(raw []byte) (model.Timeline, error) {
	var t model.Timeline
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return t, errInvalid
	}
	data, err := io.ReadAll(io.LimitReader(z, maxRaw+1))
	z.Close()
	var w storedWindow
	if err != nil || len(data) > maxRaw || json.Unmarshal(data, &w) != nil {
		return model.Timeline{}, errInvalid
	}
	return w.unpack()
}

func validate(t model.Timeline) bool {
	if len(t.Frames) == 0 || len(t.Frames) > 128 || len(t.Events) > engine.MaxEvents || len(t.Incidents) > engine.MaxIncidents {
		return false
	}
	cfg := config.Config{Depends: t.Depends}
	if cfg.Validate() != nil {
		return false
	}
	var prev time.Time
	for _, f := range t.Frames {
		if f.At.Before(prev) || len(f.Readings) > 180 {
			return false
		}
		prev = f.At
		for _, r := range f.Readings {
			if !safe(r.Kind) || !safe(r.Name) || !safe(r.State) || !safe(r.Detail) || r.DB != nil && !safe(r.DB.Engine) || r.Container != nil && !safe(r.Container.Health) {
				return false
			}
		}
	}
	okEvents := func(list []model.Event) bool {
		for _, v := range list {
			if !safe(v.Source) || !safe(v.Level) || !safe(v.Message) {
				return false
			}
		}
		return true
	}
	for _, i := range t.Incidents {
		if !safe(i.Source) || !safe(i.Symptom) || !okEvents(i.Evidence) || len(i.Evidence) > 10 || len(i.Related) > 0 {
			return false
		}
	}
	return okEvents(t.Events)
}
