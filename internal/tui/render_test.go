package tui

import (
	"strings"
	"testing"
	"time"

	"pulsedash/internal/demo"
	"pulsedash/internal/model"
)

func TestTabsResizeAndNoColor(t *testing.T) {
	data := demo.New(time.Unix(500, 0)).Engine.Snapshot()
	for _, size := range [][2]int{{30, 10}, {54, 14}, {64, 18}, {80, 24}, {112, 32}, {200, 75}} {
		for _, color := range []bool{true, false} {
			v := View{Demo: true, Color: color}
			for _, key := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "r", "?", "esc", "1", "\r"} {
				v.Key(key, data)
				rows := v.Render(data, size[0], size[1])
				if len(rows) > size[1] {
					t.Error("too tall")
				}
				for _, line := range rows {
					if !color && strings.ContainsRune(line, 27) {
						t.Fatal("unexpected ANSI")
					}
					_, n := clip(line, 1000)
					if n >= size[0] {
						t.Errorf("too wide at %v %q", size, line)
					}
				}
				if size[0] >= 54 && !strings.Contains(rows[0], "DEMO") {
					t.Errorf("simulation label missing: %q", rows[0])
				}
			}
		}
	}
}

func TestRewindSnapshot(t *testing.T) {
	now := time.Unix(500, 0)
	d := demo.New(now)
	v := View{Demo: true}
	live := d.Engine.Snapshot()
	v.Key("r", live)
	then := v.data(live).Latest()
	if then.At != now.Add(-10*time.Second) {
		t.Fatal("unexpected cursor")
	}
	for i := 1; i <= 150; i++ {
		d.Next(now.Add(time.Duration(i) * demo.Step))
	}
	live = d.Engine.Snapshot()
	if v.data(live).Latest().At != then.At {
		t.Fatal("pause drifted")
	}
	v.Key("right", live)
	if v.data(live).Latest().At != then.At.Add(time.Second) {
		t.Fatal("cursor did not move")
	}
	v.Key("l", live)
	if v.data(live).Latest().At != live.Latest().At {
		t.Fatal("resume did not go live")
	}
}
func TestIncidentJumpAndSearch(t *testing.T) {
	t0 := time.Unix(500, 0)
	data := demo.New(t0).Engine.Snapshot()
	v := View{Demo: true}
	v.Key("7", data)
	v.Key("\r", data)
	f := v.data(data).Latest()
	if r, _ := f.Find("demo-shop"); v.Tab != 7 || r.State != model.Down {
		t.Error("incident jump missed affected sample")
	}
	v.Key("l", data)
	for _, key := range []string{"/", "l", "o", "c", "k", "\r"} {
		v.Key(key, data)
	}
	if len(v.events(data)) == 0 {
		t.Fatal("expected lock results")
	}
	for _, x := range v.events(data) {
		if !strings.Contains(x.Message, "lock") {
			t.Errorf("unexpected match %+v", x)
		}
	}
	v.Key("esc", data)
	v.Key("e", data)
	for _, x := range v.events(data) {
		if x.Level == model.Info {
			t.Error("incorrect error filter")
		}
	}
}
func TestDecodeKeys(t *testing.T) {
	ch := make(chan string, 20)
	Keys(strings.NewReader("\x1b[A\x1b[B\x1b[C\x1b[D\x1b"), ch)
	for _, want := range []string{"up", "down", "right", "left", "esc"} {
		if got := <-ch; got != want {
			t.Fatalf("expected %s got %s", want, got)
		}
	}
}
func BenchmarkOverview(b *testing.B) {
	t := demo.New(time.Unix(500, 0)).Engine.Snapshot()
	v := View{Color: true, Demo: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v.Render(t, 100, 30)
	}
}

func TestDeniedIsNotAnOutage(t *testing.T) {
	now := time.Unix(200, 0)
	tline := model.Timeline{Frames: []model.Frame{{At: now, Readings: []model.Reading{
		{Name: "host", Kind: "system", Host: &model.Host{}, State: model.OK, At: now},
		{Name: "members", Kind: "web", State: model.Denied, Detail: "HTTP 403 · Access denied", At: now, Latency: 125.5, Web: &model.Web{Status: 403, Result: "access_denied"}},
	}}}}
	v := View{}
	render := func() string { return strings.Join(v.Render(tline, 104, 30), "\n") }
	row := render()
	if !strings.Contains(row, "0 down") || !strings.Contains(row, "1 restricted") || !strings.Contains(row, "Local host") || strings.Contains(row, "DEGRADED") {
		t.Error(row)
	}
	v.Key("3", tline)
	if row = render(); !strings.Contains(row, "PulseCLI lacks access") || !strings.Contains(row, "external") {
		t.Error(row)
	}
	v.Key("\r", tline)
	if row = render(); !strings.Contains(row, "1 inconclusive") || strings.Contains(row, "median") {
		t.Error(row)
	}
}

func TestMapAndIncidentKeys(t *testing.T) {
	d := demo.New(time.Unix(500, 0)).Engine.Snapshot()
	v := View{Demo: true}
	for _, key := range []string{"7", "g"} {
		v.Key(key, d)
	}
	display := func() string { return strings.Join(v.Render(d, 100, 25), "\n") }
	if v.Tab != 8 || !strings.Contains(display(), "Depends on  proxy") {
		t.Error(display())
	}
	v.Key("\r", d)
	if v.detail != "demo-shop" || !strings.Contains(display(), "HTTP 504") {
		t.Error(display())
	}
	v.Key("esc", d)
	v.Key("left", d)
	v.Key("9", d)
	if !strings.Contains(display(), "Dependency map") {
		t.Error(display())
	}
}

func TestInvestigationRowHighlight(t *testing.T) {
	timeline := demo.New(time.Unix(500, 0)).Engine.Snapshot()
	for _, tab := range []int{0, 2, 3, 4, 5, 6, 8} {
		v := View{Demo: true, Color: true, Tab: tab}
		screen := strings.Join(v.Render(timeline, 112, 32), "\n")
		if strings.Count(screen, focusStyle) != 1 {
			t.Fatalf("missing or duplicate highlight on tab %d", tab)
		}
		_, s, _ := strings.Cut(screen, focusStyle)
		row, _, ok := strings.Cut(s, "\x1b[0m")
		if !ok || Width(row) != 110 || strings.Contains(row, "\x1b") {
			t.Fatalf("fragmented highlight on tab %d: %q", tab, row)
		}
	}
}
