//go:build darwin || linux

package collect

import (
	"os"
	"syscall"
)

func openLogFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
