package history

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/demo"
	"pulsedash/internal/engine"
	"pulsedash/internal/model"
)

func TestRetentionAndReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.pulse")
	rec, err := Create(path, "demo", 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	if _, err := Create(path, "demo", time.Hour); err == nil {
		t.Fatal("clobbered existing recording")
	}
	if f, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && f.Mode().Perm() != 0600) {
		t.Fatal("non-private recording")
	}
	start := time.Now()
	for _, second := range []int{0, 5, 30, 60, 90} {
		d := demo.New(start.Add(time.Duration(second) * time.Second))
		if err := rec.Save(d.Engine.Snapshot(), false); err != nil {
			t.Fatal(err)
		}
	}
	w, err := List(path)
	if err != nil || len(w) != 3 || w[0].ID != 4 || w[2].ID != 2 {
		t.Fatalf("%+v err=%v", w, err)
	}
	if _, _, err := Read(path, 1); err == nil {
		t.Fatal("expired recording still visible")
	}
	for _, id := range []int64{0, 2} {
		hdr, session, err := Read(path, id)
		if err != nil {
			t.Fatal(err)
		}
		if hdr.ID == 0 || hdr.Mode != "demo" || hdr.Latest != "demo-shop" || (id == 0 && hdr.ID != 4) || len(session.Frames) != 121 {
			t.Fatal(hdr)
		}
		g := session.Grouped()
		if len(g.Incidents) != 1 || g.Rank(g.Incidents[0])[0].Source != "postgres" {
			t.Fatal("lost diagnosis")
		}
		before := session.Through(g.Incidents[0].At.Add(-10 * time.Second))
		if len(before.Incidents) != 0 {
			t.Fatal("future data leaked")
		}
	}
}

func TestNoLogBodies(t *testing.T) {
	now := time.Now()
	e := engine.New(map[string][]string{"api": {"jobs"}})
	secret := "Confidential customer record"
	e.Apply(model.Batch{Events: []model.Event{{Source: "jobs", Message: secret, Level: model.Error}}}, now)
	e.Apply(model.Batch{Readings: []model.Reading{{Name: "api", State: model.Down, Kind: "web", Detail: "HTTP 502"}}}, now)
	e.Tick(now)
	original := e.Snapshot()
	packed, err := encode(original)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	raw, err := io.ReadAll(z)
	if err != nil || bytes.Contains(raw, []byte(secret)) || !bytes.Contains(raw, []byte("HTTP 502")) {
		t.Fatal("privacy failure")
	}
	if original.Incidents[0].Evidence[0].Message != secret || original.Events[0].Message != secret {
		t.Fatal("pinned snapshot changed")
	}
	restored, err := decode(packed)
	if err != nil || !strings.Contains(restored.Incidents[0].Evidence[0].Message, "omitted") {
		t.Fatal(err)
	}
}

func TestRejectInvalidRecordings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-session")
	os.WriteFile(path, []byte("unrelated"), 0600)
	if _, err := List(path); err == nil {
		t.Fatal("invalid input")
	}
	if _, _, err := Read(path, 0); err == nil {
		t.Fatal("invalid input")
	}
	x := demo.New(time.Now()).Engine.Snapshot()
	x.Frames[0].Readings[0].Detail = "\x1b[2J"
	packed, _ := encode(x)
	if _, err := decode(packed); err == nil {
		t.Fatal("unsafe replay")
	}
	if _, err := decode(packed[:len(packed)/2]); err == nil {
		t.Fatal("truncated recording")
	}
}

func TestUniqueObservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.pulse")
	rec, err := Create(path, "live", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	now := time.Now()
	e := engine.New(nil)
	for i := 0; i <= 60; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		if i%15 == 0 {
			state := model.OK
			if i == 15 {
				state = model.Denied
			}
			if i == 45 {
				state = model.Down
			}
			e.Apply(model.Batch{Readings: []model.Reading{{Name: "api", Kind: "web", State: state, Web: &model.Web{}, Latency: float64(i)}}}, at)
		}
		e.Tick(at)
		if i%30 == 0 {
			if err := rec.Save(e.Snapshot(), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := ReportFile(path)
	if err != nil || len(r.Services) != 1 {
		t.Fatal(r, err)
	}
	s := r.Services[0]
	if s.Checks != 5 || s.OK != 3 || s.Down != 1 || s.Restricted != 1 || *s.AverageMS != 30 || *s.PeakMS != 60 {
		t.Fatal(s)
	}
}

func TestMinuteRetentionAcrossWindowOverlap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "short.pulse")
	rec, err := Create(path, "demo", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	start := time.Now()
	for _, seconds := range []int{0, 30, 60, 90, 96} {
		if err := rec.Save(demo.New(start.Add(time.Duration(seconds)*time.Second)).Engine.Snapshot(), true); err != nil {
			t.Fatal(err)
		}
	}
	report, err := ReportFile(path)
	if err != nil || report.To.Sub(report.From) != time.Minute {
		t.Fatal(report, err)
	}
}

func BenchmarkPack128(b *testing.B) {
	t := model.Timeline{}
	start := time.Now()
	frame := model.Frame{Readings: make([]model.Reading, 128)}
	for i := 0; i <= 120; i++ {
		frame.At = start.Add(time.Duration(i) * 500 * time.Millisecond)
		if i%10 == 0 {
			frame.Readings = make([]model.Reading, 128)
			for j := range frame.Readings {
				frame.Readings[j] = model.Reading{Name: fmt.Sprintf("web%03d", j), Kind: "web", State: model.OK, Detail: "HTTP 200", At: frame.At, Web: &model.Web{Status: 200, Result: "success", Bytes: 1500}, Latency: 25.5 + float64(j)}
			}
		}
		t.Frames = append(t.Frames, frame)
	}
	data, err := encode(t)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = decode(data); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.ReportMetric(float64(len(data)), "bytes/window")
	for i := 0; i < b.N; i++ {
		if _, err := encode(t); err != nil {
			b.Fatal(err)
		}
	}
}
