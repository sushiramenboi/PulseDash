package tui

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var setConsoleMode = kernel.NewProc("SetConsoleMode")
var bufferInfo = kernel.NewProc("GetConsoleScreenBufferInfo")

type Screen struct {
	input, output uint32
	lines         []string
}

func Size() (int, int) {
	var info struct {
		dimensions, cursor       [2]int16
		attributes               uint16
		left, top, right, bottom int16
		maximum                  [2]int16
	}
	ok, _, _ := bufferInfo.Call(os.Stdout.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 96, 28
	}
	return min(200, int(info.right)-int(info.left)+1), min(100, int(info.bottom)-int(info.top)+1)
}

func modes(s *Screen) bool {
	return syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &s.input) == nil &&
		syscall.GetConsoleMode(syscall.Handle(os.Stdout.Fd()), &s.output) == nil
}

func Interactive() bool { return os.Getenv("TERM") != "dumb" && modes(new(Screen)) }

func setMode(handle uintptr, mode uint32) error {
	ok, _, err := setConsoleMode.Call(handle, uintptr(mode))
	if ok == 0 {
		return err
	}
	return nil
}

// Win32 virtual terminal mode supplies the same cursor and escape sequences
// as the Unix reader. Always revert the output mode if input setup fails.
func Open() (*Screen, error) {
	s := new(Screen)
	if !modes(s) {
		return nil, os.ErrInvalid
	}
	const vtOutput = 0x0004
	const processedOutput = 0x0001
	const vtInput = 0x0200
	const lineEchoAndProcessed = 0x0007
	if err := setMode(os.Stdout.Fd(), s.output|vtOutput|processedOutput); err != nil {
		return nil, err
	}
	if err := setMode(os.Stdin.Fd(), s.input&^lineEchoAndProcessed|vtInput); err != nil {
		setMode(os.Stdout.Fd(), s.output)
		return nil, err
	}
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J")
	return s, nil
}

func (s *Screen) Close() {
	fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")
	setMode(os.Stdin.Fd(), s.input)
	setMode(os.Stdout.Fd(), s.output)
}

// Windows has no SIGWINCH. Checking only the dimensions also keeps frozen
// lab and replay screens responsive without sampling the host.
func NotifyResize(ch chan os.Signal) func() {
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		w, h := Size()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if x, y := Size(); x != w || y != h {
					w, h = x, y
					select {
					case ch <- nil:
					default:
					}
				}
			}
		}
	}()
	return func() { close(done) }
}

// Use console input records for timed reads. No goroutine remains blocked
// on stdin when the user switches to an SSH login, shell, or SFTP session.
var readConsoleInput = kernel.NewProc("ReadConsoleInputW")

type consoleEvent struct {
	Kind, _                 uint16
	Down                    uint32
	Repeat, Key, Scan, Char uint16
	Modifiers               uint32
}

func OpenTimed() (*Screen, error) {
	s, err := Open()
	if err != nil {
		return nil, err
	}
	// Disable VT input and quick edit for direct event reads. Keep extended flags.
	if err = setMode(os.Stdin.Fd(), s.input&^(0x0200|0x0040|0x0007)|0x0080); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func ReadTimed(b []byte) (int, error) {
	fd := os.Stdin.Fd()
	status, err := syscall.WaitForSingleObject(syscall.Handle(fd), 100)
	if err != nil || status == syscall.WAIT_TIMEOUT {
		return 0, err
	}
	var records [24]consoleEvent
	var count uint32
	ok, _, e := readConsoleInput.Call(fd, uintptr(unsafe.Pointer(&records[0])), uintptr(min(len(b)/4, len(records))), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return 0, e
	}
	n := 0
	for _, ev := range records[:count] {
		if ev.Kind != 1 || ev.Down == 0 {
			continue
		}
		var text string
		switch ev.Key {
		case 0x25:
			text = "\x1b[D"
		case 0x26:
			text = "\x1b[A"
		case 0x27:
			text = "\x1b[C"
		case 0x28:
			text = "\x1b[B"
		default:
			if ev.Char != 0 {
				text = string(rune(ev.Char))
			}
		}
		n += copy(b[n:], text)
	}
	return n, nil
}
