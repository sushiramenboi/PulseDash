package collect

import (
	"context"
	"net"
	"os"
	"syscall"
)

// Restrict discovery to local named pipes. Never inherit a remote Docker context.
func socket() string { return `\\.\pipe\docker_engine` }
func endpoints(pref string) []endpoint {
	var out []endpoint
	if pref != "system" {
		out = append(out, endpoint{"desktop", `\\.\pipe\dockerDesktopLinuxEngine`}, endpoint{"desktop-win", `\\.\pipe\dockerDesktopWindowsEngine`})
	}
	if pref != "user" {
		out = append(out, endpoint{"system", socket()})
	}
	return out
}

type pipeAddress string

func (p pipeAddress) Network() string { return "npipe" }
func (p pipeAddress) String() string  { return string(p) }

type dockerPipe struct{ *os.File }

func (p dockerPipe) LocalAddr() net.Addr  { return pipeAddress("local") }
func (p dockerPipe) RemoteAddr() net.Addr { return pipeAddress(p.Name()) }
func dialDocker(ctx context.Context, path string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allowed := false
	for _, e := range endpoints("auto") {
		if e.path == path {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, os.ErrInvalid
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Open overlapped for cancelable I/O. Do not allow a pipe server to impersonate the caller.
	const identification = 0x00100000 | 0x00010000
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|identification, 0)
	if err != nil {
		return nil, err
	}
	return dockerPipe{os.NewFile(uintptr(h), path)}, nil
}
func SocketPresent() bool {
	for _, ep := range endpoints("auto") {
		conn, err := dialDocker(context.Background(), ep.path)
		if err == nil {
			conn.Close()
			return true
		}
	}
	return false
}
