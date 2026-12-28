package host

import (
	"net"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel         = syscall.NewLazyDLL("kernel32.dll")
	times          = kernel.NewProc("GetSystemTimes")
	memory         = kernel.NewProc("GlobalMemoryStatusEx")
	space          = kernel.NewProc("GetDiskFreeSpaceExW")
	uptime         = kernel.NewProc("GetTickCount64")
	systemDir      = windowsSystemDir()
	interfaceStats = interfaceProc()
)

func windowsSystemDir() string {
	var buf [32768]uint16
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func interfaceProc() *syscall.LazyProc {
	if systemDir == "" {
		return nil
	}
	p := syscall.NewLazyDLL(filepath.Join(systemDir, "iphlpapi.dll")).NewProc("GetIfEntry2")
	if p.Find() != nil {
		return nil
	}
	return p
}

// MIB_IF_ROW2 from netioapi.h. Request one adapter at a time by index
// rather than retaining pointers into an OS-allocated interface table.
type adapterStats struct {
	luid                                                  uint64
	index                                                 uint32
	guid                                                  [16]byte
	alias, description                                    [257]uint16
	addrLen                                               uint32
	addr, permanentAddr                                   [32]byte
	mtu, kind, tunnel, media, physical, access, direction uint32
	flags                                                 byte
	operation, admin, connected                           uint32
	network                                               [16]byte
	connection                                            uint32
	txSpeed, rxSpeed                                      uint64
	inbound                                               uint64
	inputStats                                            [8]uint64
	outbound                                              uint64
	outputStats                                           [8]uint64
}

// Both supported Windows architectures use this 64-bit layout.
var _ [1352]byte = [unsafe.Sizeof(adapterStats{})]byte{}
var _ [1208]byte = [unsafe.Offsetof(adapterStats{}.inbound)]byte{}

// WindowsAdapter exposes per-interface counters to NetScope without polling an external command.
type WindowsAdapter struct {
	Name                        string
	Index                       int
	Up, Loopback, Tunnel        bool
	RX, TX, InErrors, OutErrors uint64
}

func WindowsAdapters() ([]WindowsAdapter, error) {
	if interfaceStats == nil {
		return nil, syscall.EINVAL
	}
	list, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []WindowsAdapter
	for _, iface := range list {
		row := adapterStats{index: uint32(iface.Index)}
		code, _, _ := interfaceStats.Call(uintptr(unsafe.Pointer(&row)))
		if code != 0 {
			continue
		}
		out = append(out, WindowsAdapter{Name: iface.Name, Index: iface.Index, Up: row.operation == 1,
			Loopback: iface.Flags&net.FlagLoopback != 0, Tunnel: row.kind == 131,
			RX: row.inbound, TX: row.outbound, InErrors: row.inputStats[3], OutErrors: row.outputStats[3]})
	}
	return out, nil
}
func windowsNetwork(r *raw) {
	list, _ := WindowsAdapters()
	for _, iface := range list {
		if !iface.Up || iface.Loopback || iface.Tunnel {
			continue
		}
		r.netOK = true
		r.rx += iface.RX
		r.tx += iface.TX
	}
}

func counters() raw {
	var r raw
	var idle, kernelTicks, userTicks uint64
	if ok, _, _ := times.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernelTicks)), uintptr(unsafe.Pointer(&userTicks))); ok != 0 {
		r.total = kernelTicks + userTicks // The kernel count already includes idle ticks.
		r.busy = r.total - min(idle, r.total)
	}
	var mem struct {
		size, load          uint32
		physical, available uint64
		rest                [5]uint64
	}
	mem.size = uint32(unsafe.Sizeof(mem))
	if ok, _, _ := memory.Call(uintptr(unsafe.Pointer(&mem))); ok != 0 {
		r.host.MemoryTotal = mem.physical
		r.host.MemoryUsed = mem.physical - min(mem.available, mem.physical)
	}
	if volume := filepath.VolumeName(systemDir); volume != "" {
		root, _ := syscall.UTF16PtrFromString(volume + "\\")
		var free, total uint64
		if ok, _, _ := space.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), 0); ok != 0 {
			r.host.DiskTotal = total
			r.host.DiskUsed = total - min(total, free)
		}
	}
	ms, _, _ := uptime.Call()
	r.host.Uptime = int64(ms / 1000)
	windowsNetwork(&r)
	return r
}
