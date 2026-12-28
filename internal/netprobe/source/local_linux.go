//go:build linux

package source

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Linux support uses the local network namespace only.
type Local struct{}

func (*Local) Info() Info   { return Info{Name: "Linux · /proc/net/dev"} }
func (*Local) Close() error { return nil }
func (*Local) Read(ctx context.Context) Frame {
	f := Frame{At: time.Now(), Err: ctx.Err()}
	if f.Err != nil {
		return f
	}
	ifs, err := net.Interfaces()
	if err != nil {
		f.Err = err
		return f
	}
	dev, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		f.Err = err
		return f
	}
	route, _ := os.ReadFile("/proc/net/route")
	primary := ""
	metric := int(^uint(0) >> 1)
	for _, row := range strings.Split(string(route), "\n") {
		a := strings.Fields(row)
		if len(a) < 8 || a[1] != "00000000" || a[7] != "00000000" {
			continue
		}
		cost, err := strconv.Atoi(a[6])
		if err == nil && cost < metric {
			primary, metric = a[0], cost
		}
	}
	for _, row := range strings.Split(string(dev), "\n") {
		name, line, ok := strings.Cut(row, ":")
		name = strings.TrimSpace(name)
		fields := strings.Fields(line)
		if !ok || !ValidName(name) || len(fields) < 16 {
			continue
		}
		var v [4]uint64
		for i, pos := range []int{0, 8, 2, 10} {
			v[i], err = strconv.ParseUint(fields[pos], 10, 64)
			if err != nil {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		for _, nic := range ifs {
			if nic.Name == name {
				f.Links = append(f.Links, Link{Name: name, Index: nic.Index, Primary: name == primary,
					Up: nic.Flags&net.FlagUp != 0 && nic.Flags&net.FlagRunning != 0, Loopback: nic.Flags&net.FlagLoopback != 0,
					RX: v[0], TX: v[1], InErrors: v[2], OutErrors: v[3]})
				break
			}
		}
	}
	f.At = time.Now()
	if len(f.Links) == 0 {
		f.Err = ErrUnavailable
	}
	Sort(f.Links)
	return f
}
