// Package tui implements a keyboard-driven terminal view. Terminal-specific
// control sequences live here, isolated from the sampling and incident code.
package tui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

func (s *Screen) Draw(lines []string) {
	var b strings.Builder
	if len(s.lines) != len(lines) {
		b.WriteString("\x1b[2J")
		s.lines = nil
	}
	for i, l := range lines {
		if i < len(s.lines) && s.lines[i] == l {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[K", i+1, l)
	}
	if b.Len() > 0 {
		io.WriteString(os.Stdout, b.String())
	}
	s.lines = lines
}

// Decode fragmented escape sequences without delaying ordinary input.
func Keys(in io.Reader, out chan<- string) {
	defer close(out)
	r := bufio.NewReader(in)
	for {
		x, _, err := r.ReadRune()
		if err != nil {
			return
		}
		key := string(x)
		if x == 27 {
			key = "esc"
			if r.Buffered() > 0 {
				next, _ := r.Peek(1)
				if next[0] == '[' || next[0] == 'O' {
					r.ReadByte()
					for i := 0; i < 12; i++ {
						c, err := r.ReadByte()
						if err != nil {
							return
						}
						if c >= 0x40 && c <= 0x7e {
							key = map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left"}[c]
							break
						}
					}
				}
			}
		}
		if key != "" {
			out <- key
		}
	}
}
