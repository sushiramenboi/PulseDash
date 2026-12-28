package ui

import (
	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
	"time"
)

type Page int

const (
	Overview Page = iota
	Interfaces
	Activity
	Rewind
	Doctor
	Help
)

type View struct {
	HostLabel string
	M         *stream.Monitor
	Info      source.Info
	Page      Page
	Window    time.Duration
	Cursor    time.Time
	Row       int
	Color     bool
	points    []stream.Point
}

func (v *View) End() time.Time {
	if v.Cursor.IsZero() {
		return v.M.At
	}
	if t := v.M.Current(); t != nil && v.Cursor.Before(t.Oldest()) {
		v.Cursor = t.Oldest()
	}
	return v.Cursor
}
func (v *View) rewind(d time.Duration) {
	t := v.M.Current()
	if t == nil {
		return
	}
	at := v.End().Add(d)
	if at.Before(t.Oldest()) {
		at = t.Oldest()
	}
	if at.After(v.M.At) {
		at = v.M.At
	}
	v.Cursor = at
	v.Page = Rewind
}

func (v *View) zoom(bigger bool) {
	spans := []time.Duration{5 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute, stream.History}
	if bigger {
		for _, d := range spans {
			if d > v.Window {
				v.Window = d
				return
			}
		}
	} else {
		for i := len(spans) - 1; i >= 0; i-- {
			if spans[i] < v.Window {
				v.Window = spans[i]
				return
			}
		}
	}
}

// Key handles decoded terminal keys. The data stream is never paused.
func (v *View) Key(k string) bool {
	switch k {
	case "q", "Q", "\x03", "\x04":
		return true
	case "1", "esc":
		v.Page = Overview
		v.Cursor = time.Time{}
	case "2":
		v.Cursor = time.Time{}
		v.Page = Interfaces
		for i, n := range v.M.Links {
			if n.Name == v.M.Selected {
				v.Row = i
			}
		}
	case "3":
		v.Page = Activity
	case "9":
		v.rewind(0)
	case "d", "D":
		v.Cursor = time.Time{}
		v.Page = Doctor
	case "?":
		v.Page = Help
	case "l", "L":
		v.Cursor = time.Time{}
		v.Page = Overview
	case " ":
		if v.Cursor.IsZero() {
			v.rewind(0)
		} else {
			v.Cursor = time.Time{}
			v.Page = Overview
		}
	case "left", "h":
		v.rewind(-5 * time.Second)
	case "right", "f":
		v.rewind(5 * time.Second)
	case "up", "k":
		if v.Page == Interfaces {
			v.Row = max(0, v.Row-1)
		} else {
			v.rewind(-time.Second)
		}
	case "down", "j":
		if v.Page == Interfaces {
			v.Row = max(0, min(len(v.M.Links)-1, v.Row+1))
		} else {
			v.rewind(time.Second)
		}
	case "[", "-":
		v.zoom(false)
	case "]", "+":
		v.zoom(true)
	case "p", "P":
		if t := v.M.Current(); t != nil {
			v.points = t.Window(v.points, v.End(), v.Window)
			peak := stream.Analyze(v.points).PeakIn
			if peak.Valid() {
				v.Cursor = peak.At
				v.Page = Rewind
			}
		}
	case "\r", "\n":
		if v.Page == Interfaces && v.Row < len(v.M.Links) {
			if v.M.Select(v.M.Links[v.Row].Name) {
				v.Page = Overview
				v.Cursor = time.Time{}
			}
		} else if v.Page == Activity || v.Page == Overview {
			v.rewind(0)
		}
	}
	return false
}
