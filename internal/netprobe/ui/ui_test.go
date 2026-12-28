package ui

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
)

func simulated() (*View, *source.Demo) {
	d := &source.Demo{Start: time.Unix(1700000000, 0)}
	m := stream.New(500*time.Millisecond, "")
	for i := -1800; i <= 0; i++ {
		m.Add(d.Sample(d.Start.Add(time.Duration(i) * m.Period)))
	}
	return &View{M: m, Info: d.Info(), Window: time.Minute}, d
}

func TestRewindWhileCollecting(t *testing.T) {
	v, d := simulated()
	v.Key("p")
	t0 := v.Cursor
	if v.Page != Rewind || !t0.Before(v.M.At) {
		t.Fatal("peak seek")
	}
	rows := strings.Join(v.Render(88, 24), "\n")
	if !strings.Contains(rows, "AT CURSOR") || !strings.Contains(rows, "bytes in") {
		t.Fatal(rows)
	}
	for i := 1; i < 11; i++ {
		v.M.Add(d.Sample(d.Start.Add(time.Duration(i) * v.M.Period)))
	}
	if v.End() != t0 || !v.M.At.After(d.Start) {
		t.Fatal("paused the producer or lost the cursor")
	}
	v.Key("left")
	if !v.Cursor.Equal(t0.Add(-5 * time.Second)) {
		t.Fatal("step")
	}
	v.Key("l")
	if !v.Cursor.IsZero() || v.End() != v.M.At {
		t.Fatal("live resume")
	}
	v.Key("2")
	v.Key("down")
	v.Key("\r")
	if v.M.Selected != "demo1" {
		t.Fatal("link picker")
	}
	v.Key("9")
	v.Key("[")
	if v.Window != 30*time.Second {
		t.Fatal("zoom")
	}
	v.Key("]")
	if v.Window != time.Minute {
		t.Fatal("zoom out")
	}
	if !v.Key("q") {
		t.Fatal("quit")
	}
}

func TestScreenSizeAndLabels(t *testing.T) {
	v, _ := simulated()
	for _, size := range [][2]int{{3, 2}, {40, 8}, {64, 17}, {73, 21}, {80, 24}, {110, 40}, {160, 52}} {
		for _, k := range []string{"1", "2", "3", "9", "d", "?"} {
			v.Key(k)
			rows := v.Render(size[0], size[1])
			if len(rows) > size[1] {
				t.Fatal("too tall")
			}
			for _, row := range rows {
				if utf8.RuneCountInString(row) > size[0] || strings.Contains(row, "\x1b") {
					t.Fatalf("bad row at %v: %q", size, row)
				}
			}
			if size[0] >= 40 && !strings.Contains(strings.Join(rows, "\n"), "SIMULATED") {
				t.Fatalf("missing demo label %v", size)
			}
		}
	}
}
func TestIdleAndMissing(t *testing.T) {
	rows := Graph([]float64{-1, 0, 1}, 1)
	if rows[0] != "·─█" {
		t.Fatal(rows)
	}
	v, _ := simulated()
	v.M.Select("demo2")
	if got := strings.Join(v.Render(80, 24), "\n"); !strings.Contains(got, "Interface down") || strings.Contains(got, "0 b/s") {
		t.Fatal(got)
	}
}
func TestNoData(t *testing.T) {
	m := stream.New(time.Second, "")
	m.Add(source.Frame{At: time.Now(), Err: source.ErrUnavailable})
	v := View{M: m, Window: time.Minute}
	for _, k := range []string{"9", "p", "2", "down", "\r", "3", "?", "d", "1"} {
		v.Key(k)
		v.Render(72, 20)
	}
	if strings.Contains(strings.Join(v.Render(72, 20), "\n"), "0 b/s") {
		t.Fatal("invented idle rate")
	}
}

func BenchmarkRender(b *testing.B) {
	v, _ := simulated()
	v.Color = true
	v.Window = stream.History
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v.Render(110, 32)
	}
}

func TestInterfaceFocus(t *testing.T) {
	v, _ := simulated()
	v.Color = true
	v.Key("2")
	for _, name := range []string{"demo0", "demo1"} {
		s := strings.Join(v.Render(92, 28), "\n")
		_, selected, ok := strings.Cut(s, "\x1b[48;2;"+cyan+"m")
		row, _, _ := strings.Cut(selected, "\x1b[0m")
		if !ok || !strings.Contains(row, name) {
			t.Fatalf("no selection for %s", name)
		}
		v.Key("down")
	}
}
