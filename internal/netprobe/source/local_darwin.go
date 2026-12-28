//go:build darwin

package source

import (
	"context"
	"encoding/binary"
	"syscall"
	"time"
)

// Darwin exports a routing information base via a read-only sysctl. This
// doesn't open a route socket or send requests to a gateway.
type Local struct {
	primary int
	checked time.Time
}

func (*Local) Info() Info   { return Info{Name: "macOS · NET_RT_IFLIST2"} }
func (*Local) Close() error { return nil }
func (l *Local) Read(ctx context.Context) Frame {
	if err := ctx.Err(); err != nil {
		return Frame{At: time.Now(), Err: err}
	}
	if time.Since(l.checked) >= 5*time.Second {
		l.checked = time.Now()
		if b, err := syscall.RouteRIB(syscall.NET_RT_DUMP, 0); err == nil {
			l.primary = defaultIndex(b)
		} else {
			l.primary = 0
		}
	}
	b, err := syscall.RouteRIB(syscall.NET_RT_IFLIST2, 0)
	f := Frame{At: time.Now(), Err: err}
	if err == nil {
		f.Links, f.Err = parseLinks(b, l.primary)
	}
	return f
}

// See <net/if.h> if_msghdr2, <net/if_var.h> if_data64 and
// <net/if_dl.h> sockaddr_dl. The Darwin LP64 layout is shared by arm64
// and amd64. Check all boundaries before decoding and ignore non-link data.
func parseLinks(b []byte, primary int) ([]Link, error) {
	const header = 160
	const data = 32
	le := binary.LittleEndian
	links := make([]Link, 0, 24)
	for len(b) > 0 {
		if len(b) < 4 {
			return nil, ErrUnavailable
		}
		n := int(le.Uint16(b))
		if n < 4 || n > len(b) {
			return nil, ErrUnavailable
		}
		m := b[:n]
		b = b[n:]
		if m[2] != syscall.RTM_VERSION || m[3] != syscall.RTM_IFINFO2 {
			continue
		}
		if len(m) < header+8 {
			return nil, ErrUnavailable
		}
		sa := m[header:]
		if sa[1] != syscall.AF_LINK {
			continue
		}
		end := 8 + int(sa[5])
		if end > len(sa) || end > int(sa[0]) {
			return nil, ErrUnavailable
		}
		name := string(sa[8:end])
		if !ValidName(name) {
			continue
		}
		index := int(le.Uint16(m[12:]))
		flags := le.Uint32(m[8:])
		d := m[data:header]
		links = append(links, Link{
			Name: name, Index: index, Primary: index != 0 && index == primary,
			Up:       flags&syscall.IFF_UP != 0 && flags&syscall.IFF_RUNNING != 0,
			Loopback: flags&syscall.IFF_LOOPBACK != 0,
			RX:       le.Uint64(d[64:]), TX: le.Uint64(d[72:]),
			InErrors: le.Uint64(d[32:]), OutErrors: le.Uint64(d[48:]),
		})
	}
	if len(links) == 0 {
		return nil, ErrUnavailable
	}
	Sort(links)
	return links, nil
}

// Check only unscoped default routes. Prefer IPv4 and fall back to IPv6.
// A split VPN's more specific routes need not use this interface.
func defaultIndex(b []byte) int {
	// Darwin aligns routing messages to 4 bytes, which is not necessarily
	// pointer aligned on arm64. Decode the wire fields without pointer casts.
	le := binary.LittleEndian
	var v6 int
	for len(b) >= 4 {
		n := int(le.Uint16(b))
		if n < 4 || n > len(b) {
			break
		}
		m := b[:n]
		b = b[n:]
		if n < syscall.SizeofRtMsghdr || m[2] != syscall.RTM_VERSION || m[3] != syscall.RTM_GET {
			continue
		}
		index := int(le.Uint16(m[4:]))
		flags := le.Uint32(m[8:])
		if index == 0 || flags&syscall.RTF_UP == 0 || flags&(syscall.RTF_HOST|syscall.RTF_IFSCOPE|syscall.RTF_REJECT|syscall.RTF_BLACKHOLE) != 0 {
			continue
		}
		fields := le.Uint32(m[12:])
		if fields&syscall.RTA_DST == 0 {
			continue
		}
		dst, tail, ok := nextAddr(m[syscall.SizeofRtMsghdr:])
		if !ok || len(dst) < 2 {
			continue
		}
		start, stop := 4, 8
		switch dst[1] {
		case syscall.AF_INET:
		case syscall.AF_INET6:
			start, stop = 8, 24
		default:
			continue
		}
		if len(dst) < stop || !allZero(dst[start:stop]) {
			continue
		}
		if fields&syscall.RTA_GATEWAY != 0 {
			_, tail, ok = nextAddr(tail)
			if !ok {
				continue
			}
		}
		if fields&syscall.RTA_NETMASK != 0 {
			mask, _, ok := nextAddr(tail)
			if !ok || len(mask) > start && !allZero(mask[start:min(stop, len(mask))]) {
				continue
			}
		}
		if dst[1] == syscall.AF_INET {
			return index
		}
		v6 = index
	}
	return v6
}

func allZero(b []byte) bool {
	for _, n := range b {
		if n != 0 {
			return false
		}
	}
	return true
}

// A zero-length mask still occupies one four-byte slot.
func nextAddr(b []byte) ([]byte, []byte, bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := int(b[0])
	step := max(4, (n+3)&^3)
	if step > len(b) {
		return nil, nil, false
	}
	return b[:n], b[step:], true
}
