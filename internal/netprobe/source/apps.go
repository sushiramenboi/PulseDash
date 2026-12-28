package source

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Process counters have different coverage than a single interface. Keep them
// out of interface totals. Only the explicit "apps" command requests them.
var ErrApps = errors.New("macOS process counters unavailable. Try Activity Monitor → Network. Local interface monitoring still works")

type App struct {
	Name string `json:"process"`
	RX   uint64 `json:"rx_bytes"`
	TX   uint64 `json:"tx_bytes"`
}

func processLabel(s string) string {
	return strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return -1
		}
		return c
	}, strings.TrimSpace(s))
}

// Parse one numeric per-process CSV sample, using the header, since the column
// order can change. Discard unfamiliar rows, duplicate names and missing data.
func processCSV(input io.Reader) (map[string]App, error) {
	reader := csv.NewReader(input)
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	in, out, proc := -1, -1, -1
	result := make(map[string]App)
	seen := make(map[string]bool)
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrApps
		}
		if proc < 0 {
			for i, name := range row {
				switch strings.TrimSpace(name) {
				case "bytes_in":
					in = i
				case "bytes_out":
					out = i
				}
			}
			if min(in, out) >= 1 {
				proc = min(in, out) - 1
			}
			continue
		}
		if len(row) <= max(in, out) {
			continue
		}
		key := strings.TrimSpace(row[proc])
		name := processLabel(key)
		if name == "" || len(name) > 256 {
			continue
		}
		rx, e1 := strconv.ParseUint(strings.TrimSpace(row[in]), 10, 64)
		tx, e2 := strconv.ParseUint(strings.TrimSpace(row[out]), 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		if seen[key] {
			delete(result, key)
			continue
		}
		seen[key] = true
		result[key] = App{Name: name, RX: rx, TX: tx}
	}
	if len(result) == 0 {
		return nil, ErrApps
	}
	return result, nil
}

func processRead(ctx context.Context) (map[string]App, error) {
	if runtime.GOOS != "darwin" {
		return nil, ErrApps
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/nettop", "-P", "-n", "-x", "-L", "1", "-J", "bytes_in,bytes_out")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, ErrApps
	}
	if cmd.Start() != nil {
		return nil, ErrApps
	}
	limit := &io.LimitedReader{R: pipe, N: 4 << 20}
	sample, err := processCSV(limit)
	if limit.N == 0 || err != nil {
		cancel()
	}
	if cmd.Wait() != nil || err != nil || limit.N == 0 {
		return nil, ErrApps
	}
	return sample, nil
}

func appDeltas(a, b map[string]App) []App {
	out := make([]App, 0)
	for key, v := range b {
		p, ok := a[key]
		if !ok || v.RX < p.RX || v.TX < p.TX {
			continue
		}
		v.RX -= p.RX
		v.TX -= p.TX
		out = append(out, v)
	}
	slices.SortFunc(out, func(x, y App) int {
		a, b := float64(x.RX)+float64(x.TX), float64(y.RX)+float64(y.TX)
		if a > b {
			return -1
		}
		if a < b {
			return 1
		}
		return strings.Compare(x.Name, y.Name)
	})
	return out[:min(len(out), 10)]
}

func Apps(ctx context.Context, interval time.Duration, demo bool) ([]App, time.Duration, error) {
	if demo {
		return []App{{"Demo Browser.101", 5250000, 72000}, {"Demo Sync.102", 125000, 1500000}, {"Demo Player.103", 320000, 2400}}, time.Second, nil
	}
	a, err := processRead(ctx)
	if err != nil {
		return nil, 0, err
	}
	start := time.Now()
	select {
	case <-time.After(interval):
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	b, err := processRead(ctx)
	if err != nil {
		return nil, 0, err
	}
	elapsed := time.Since(start)
	changes := appDeltas(a, b)
	if len(changes) == 0 {
		return nil, 0, ErrApps
	}
	return changes, elapsed, nil
}
