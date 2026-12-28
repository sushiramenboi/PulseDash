//go:build linux || darwin

package tui

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

func NotifyResize(ch chan os.Signal) func() {
	signal.Notify(ch, syscall.SIGWINCH)
	return func() { signal.Stop(ch) }
}

func ioctl(fd, op uintptr, value unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, op, uintptr(value))
	if errno != 0 {
		return errno
	}
	return nil
}
func Size() (int, int) {
	var size [4]uint16
	if ioctl(os.Stdout.Fd(), syscall.TIOCGWINSZ, unsafe.Pointer(&size)) != nil || size[0] == 0 || size[1] == 0 {
		return 96, 28
	}
	return min(int(size[1]), 200), min(int(size[0]), 100)
}
func Interactive() bool {
	var a syscall.Termios
	return ioctl(os.Stdin.Fd(), getAttr, unsafe.Pointer(&a)) == nil && ioctl(os.Stdout.Fd(), getAttr, unsafe.Pointer(&a)) == nil && os.Getenv("TERM") != "dumb"
}

type Screen struct {
	old   syscall.Termios
	lines []string
}

func Open() (*Screen, error) {
	s := new(Screen)
	if err := ioctl(os.Stdin.Fd(), getAttr, unsafe.Pointer(&s.old)); err != nil {
		return nil, err
	}
	raw := s.old
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Iflag &^= syscall.IXON | syscall.ICRNL
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctl(os.Stdin.Fd(), setAttr, unsafe.Pointer(&raw)); err != nil {
		return nil, err
	}
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J")
	return s, nil
}
func (s *Screen) Close() {
	ioctl(os.Stdin.Fd(), setAttr, unsafe.Pointer(&s.old))
	fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")
}

// OpenTimed keeps the UI single-reader. No input goroutine can consume input
// meant for an interactive SSH session while the dashboard is suspended.
func OpenTimed() (*Screen, error) {
	s, err := Open()
	if err != nil {
		return nil, err
	}
	var t syscall.Termios
	if err = ioctl(os.Stdin.Fd(), getAttr, unsafe.Pointer(&t)); err == nil {
		t.Cc[syscall.VMIN] = 0
		t.Cc[syscall.VTIME] = 1
		err = ioctl(os.Stdin.Fd(), setAttr, unsafe.Pointer(&t))
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func ReadTimed(b []byte) (int, error) { return syscall.Read(int(os.Stdin.Fd()), b) }
