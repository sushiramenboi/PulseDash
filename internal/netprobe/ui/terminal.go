package ui

import (
	"context"
	"fmt"
	"os"
	"pulsedash/internal/tui"
	"strings"
	"time"

	"pulsedash/internal/netprobe/source"
)

func Interactive() bool { return tui.Interactive() }

// draw replaces only changed rows. Keep all terminal output on one goroutine.
func draw(prev, rows []string, clear bool) error {
	var b strings.Builder
	if clear {
		b.WriteString("\x1b[2J")
	}
	for i, row := range rows {
		if !clear && i < len(prev) && prev[i] == row {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;1H\x1b[2K%s", i+1, row)
	}
	if b.Len() == 0 {
		return nil
	}
	_, err := os.Stdout.WriteString(b.String())
	return err
}

func keys(ctx context.Context) <-chan byte {
	out := make(chan byte, 32)
	go func() {
		defer close(out)
		var buf [64]byte
		for {
			n, err := os.Stdin.Read(buf[:])
			if err != nil {
				return
			}
			for _, ch := range buf[:n] {
				select {
				case out <- ch:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

func (v *View) Run(ctx context.Context, frames <-chan source.Frame) error {
	screen, err := tui.Open()
	if err != nil {
		return err
	}
	defer screen.Close()
	fmt.Print("\x1b[?7l")
	defer fmt.Print("\x1b[?7h")
	resize := make(chan os.Signal, 1)
	stop := tui.NotifyResize(resize)
	defer stop()
	input := keys(ctx)
	var prev []string
	var esc <-chan time.Time
	stateEsc := 0
	w, h := tui.Size()
	clear := true
	for {
		rows := v.Render(w, h)
		if err := draw(prev, rows, clear); err != nil {
			return err
		}
		prev = rows
		clear = false
	wait:
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-resize:
				w, h = tui.Size()
				clear = true
			case frame, ok := <-frames:
				if !ok {
					return nil
				}
				v.M.Add(frame)
			case <-esc:
				stateEsc = 0
				esc = nil
				v.Key("esc")
			case b, ok := <-input:
				if !ok {
					return nil
				}
				if b == 27 {
					stateEsc = 1
					esc = time.After(60 * time.Millisecond)
					continue wait
				}
				if stateEsc == 1 && (b == '[' || b == 'O') {
					stateEsc = 2
					continue wait
				}
				k := string(b)
				if stateEsc == 2 {
					if b < 0x40 || b > 0x7e {
						continue wait
					}
					k = map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left"}[b]
				}
				stateEsc = 0
				esc = nil
				if v.Key(k) {
					return nil
				}
			}
			break wait
		}
	}
}
