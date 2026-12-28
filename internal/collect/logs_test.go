package collect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

func TestParseAndMask(t *testing.T) {
	for _, s := range []string{"Authorization: Bearer HIDDEN", "postgres://x:HIDDEN@localhost", "email=HIDDEN", "select HIDDEN from t", "?q=HIDDEN", "Cookie: HIDDEN", "api-key=HIDDEN", `{"level":"error","msg":"failure","password":"HIDDEN"}`, `{"message":"HIDDEN"`} {
		v := parseLog("test", []byte(s))
		if strings.Contains(v.Message, "HIDDEN") {
			t.Fatalf("sensitive value retained: %s", v.Message)
		}
	}
	v := parseLog("test", []byte(`{"time":"2026-01-01T10:00:00Z","level":"error","msg":"bad\u001b[1m upstream 192.0.2.1"}`))
	if strings.ContainsAny(v.Message, "\x1b\n") || v.Level != model.Error || v.Origin.IsZero() || !strings.Contains(v.Message, "[ip]") {
		t.Fatalf("unexpected event %+v", v)
	}
}
func TestTailRotationAndTruncation(t *testing.T) {
	fn := filepath.Join(t.TempDir(), "app.log")
	appendText := func(s string, truncate bool) {
		flag := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		if truncate {
			flag |= os.O_TRUNC
		}
		f, err := os.OpenFile(fn, flag, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(s); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	appendText("historical\n", true)
	tail := tail{cfg: config.Log{Name: "api", Path: fn}}
	if b := tail.read(); len(b.Events) != 1 || b.Events[0].Message != "Following new log entries" {
		t.Fatal("read old logs at startup")
	}
	appendText("new", false)
	if len(tail.read().Events) != 0 {
		t.Error("premature emission")
	}
	appendText(" message\n", false)
	if e := tail.read().Events; len(e) != 1 || e[0].Message != "new message" {
		t.Fatal(e)
	}
	if err := os.Rename(fn, fn+".old"); err != nil {
		t.Fatal(err)
	}
	if e := tail.read().Events; len(e) != 1 || e[0].Level != model.Warn {
		t.Fatal("missing file")
	}
	appendText("after rotation\n", true)
	if e := tail.read().Events; len(e) != 2 || e[1].Message != "after rotation" {
		t.Fatal(e)
	}
	appendText("ok\n", true)
	if e := tail.read().Events; len(e) != 1 || e[0].Message != "ok" {
		t.Fatal(e)
	}
}
func TestBackpressure(t *testing.T) {
	s := &Session{Logs: make(chan model.Batch, 1)}
	var lines splitter
	var batch model.Batch
	lines.push(&batch, "api", []byte(strings.Repeat("a", maxLine+1)))
	lines.push(&batch, "api", []byte("sensitive trailing fragment\n"+strings.Repeat("normal line\n", maxBatch+2)))
	if len(batch.Events) != maxBatch || batch.Dropped != 3 || batch.Events[0].Message != "normal line" {
		t.Error("incorrect line or batch limit")
	}
	s.log(batch)
	s.log(batch)
	if s.Lost() != uint64(maxBatch+3) || s.Lost() != 0 {
		t.Fatal("loss counter")
	}
}
func FuzzLogs(f *testing.F) {
	f.Add([]byte("2026-12-27T10:34:00Z error message"))
	f.Add([]byte("\x1b]52;evil\a"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > maxLine {
			return
		}
		s := parseLog("test", data).Message
		if !utf8.ValidString(s) || len(s) > 384 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			t.Fatal("unsafe output")
		}
	})
}
