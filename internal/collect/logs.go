package collect

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

const maxLine = 8192
const maxBatch = 128

var risky = regexp.MustCompile(`(?i)(\b[A-Z_][A-Z_0-9]*\s*=|pass(word|wd)?\s*[=:]|password|token|secret|session[_-]?id|api[ _-]?key|authorization|credential|cookie|bearer\s|private key|:\/\/[^ ]+@|(?:postgres(?:ql)?|mysql):\/\/|\b(?:select|update|insert|delete|alter|create|drop|execute|query|statement)\b|\b(?:email|address|phone|ssn|name|user)\s*[=:]|[\w.+-]+@[\w.-]+|\b[0-9]{3}[- ][0-9]{2}[- ][0-9]{4}\b)`)
var query = regexp.MustCompile(`\?[^\s"]+`)
var address = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
var errorWords = regexp.MustCompile(`(?i)\b(error|err|failed|fatal|panic|critical|exception|timeout|timed out|5[0-9][0-9])\b`)
var warnWords = regexp.MustCompile(`(?i)\b(warning|warn|retry|slow|waiting|blocked)\b`)

// Strip control characters before rendering. Ignore arbitrary JSON fields
// (notably request headers, parameters and nested payloads).
func parseLog(name string, raw []byte) model.Event {
	v := model.Event{Level: model.Info, Source: name}
	line := strings.TrimSpace(string(raw))
	var stamp, level string
	if pos := strings.IndexByte(line, ' '); pos > 0 {
		if t, err := time.Parse(time.RFC3339Nano, line[:pos]); err == nil {
			v.Origin = t
			line = strings.TrimSpace(line[pos+1:])
		}
	}
	if strings.HasPrefix(line, "{") {
		var x struct{ Message, Msg, Level, Severity, Time, Timestamp string }
		if json.Unmarshal([]byte(line), &x) != nil {
			line = "[malformed JSON omitted]"
		} else {
			level = x.Level + " " + x.Severity
			line = x.Message
			if line == "" {
				line = x.Msg
			}
			if line == "" {
				line = "[structured event]"
			}
			stamp = x.Time
			if stamp == "" {
				stamp = x.Timestamp
			}
			if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				v.Origin = t
			}
		}
	}
	line = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf) || c == utf8.RuneError {
			return ' '
		}
		return c
	}, line))
	switch {
	case errorWords.MatchString(level + " " + line):
		v.Level = model.Error
	case warnWords.MatchString(level + " " + line):
		v.Level = model.Warn
	}
	if risky.MatchString(line) {
		line = "[sensitive or SQL content hidden]"
	} else {
		line = query.ReplaceAllString(line, "?[hidden]")
		line = address.ReplaceAllString(line, "[ip]")
	}
	if len(line) > 384 {
		line = strings.ToValidUTF8(line[:380], "") + "…"
	}
	v.Message = strings.Clone(line)
	return v
}

// Fragmentation is common with both file tails and Docker multiplexing.
// Discard entire oversize lines so a later fragment cannot expose a secret.
type splitter struct {
	partial  []byte
	skipping bool
}

func (s *splitter) push(b *model.Batch, name string, p []byte) {
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		n := i
		if n < 0 {
			n = len(p)
		}
		if !s.skipping {
			if len(s.partial)+n > maxLine {
				s.skipping = true
				s.partial = nil
				b.Dropped++
			} else {
				s.partial = append(s.partial, p[:n]...)
			}
		}
		if i < 0 {
			return
		}
		if !s.skipping && len(s.partial) > 0 {
			if len(b.Events) < maxBatch {
				v := parseLog(name, s.partial)
				if v.Message != "" {
					b.Events = append(b.Events, v)
				}
			} else {
				b.Dropped++
			}
		}
		s.partial = s.partial[:0]
		s.skipping = false
		p = p[n+1:]
	}
}

type tail struct {
	cfg          config.Log
	file         os.FileInfo
	offset       int64
	seen, failed bool
	lines        splitter
}

func (t *tail) read() model.Batch {
	var b model.Batch
	fail := func() model.Batch {
		if !t.failed {
			b.Events = append(b.Events, model.Event{Source: t.cfg.Name, Level: model.Warn, Message: "Log file unavailable · retrying"})
		}
		t.failed = true
		return b
	}
	f, err := openLogFile(t.cfg.Path)
	if err != nil {
		return fail()
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return fail()
	}
	if t.failed {
		b.Events = append(b.Events, model.Event{Source: t.cfg.Name, Level: model.Info, Message: "Log file available"})
	}
	if !t.seen && !t.failed {
		b.Events = append(b.Events, model.Event{Source: t.cfg.Name, Level: model.Info, Message: "Following new log entries"})
	}
	t.failed = false
	if t.file == nil || !os.SameFile(t.file, fi) || fi.Size() < t.offset {
		t.lines = splitter{}
		t.offset = 0
		// Begin at EOF. Historical file contents cannot establish a current failure.
		if !t.seen {
			t.offset = fi.Size()
			t.seen = true
		}
	}
	t.file = fi
	if fi.Size() == t.offset {
		return b
	}
	if fi.Size()-t.offset > 256<<10 {
		t.offset = fi.Size() - (64 << 10)
		t.lines = splitter{skipping: true}
		b.Events = append(b.Events, model.Event{Source: t.cfg.Name, Level: model.Warn, Message: "Log gap · skipped backlog over 256 KiB"})
		b.Dropped++
	}
	buf := make([]byte, min(65536, fi.Size()-t.offset))
	n, err := f.ReadAt(buf, t.offset)
	if err != nil && err != io.EOF {
		return fail()
	}
	t.offset += int64(n)
	t.lines.push(&b, t.cfg.Name, buf[:n])
	return b
}
