package host

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

func read(name string) string { b, _ := os.ReadFile("/proc/" + name); return string(b) }
func number(s string) uint64  { v, _ := strconv.ParseUint(s, 10, 64); return v }

func counters() raw {
	var r raw
	// guest and guest_nice are already part of user and nice.
	fields := strings.Fields(strings.SplitN(read("stat"), "\n", 2)[0])
	for i := 1; i < len(fields) && i <= 8; i++ {
		n := number(fields[i])
		r.total += n
		if i != 4 && i != 5 {
			r.busy += n
		}
	}
	var available uint64
	for _, line := range strings.Split(read("meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			r.host.MemoryTotal = number(f[1]) * 1024
		case "MemAvailable:":
			available = number(f[1]) * 1024
		}
	}
	r.host.MemoryUsed = r.host.MemoryTotal - min(r.host.MemoryTotal, available)
	if f := strings.Fields(read("uptime")); len(f) > 0 {
		v, _ := strconv.ParseFloat(f[0], 64)
		r.host.Uptime = int64(v)
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		r.host.DiskTotal = fs.Blocks * uint64(fs.Bsize)
		r.host.DiskUsed = (fs.Blocks - fs.Bavail) * uint64(fs.Bsize)
	}
	for _, line := range strings.Split(read("net/dev"), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] == "lo:" || strings.HasPrefix(f[0], "veth") || strings.HasPrefix(f[0], "docker") || strings.HasPrefix(f[0], "br-") {
			continue
		}
		r.rx += number(f[1])
		r.tx += number(f[9])
		r.netOK = true
	}
	for _, line := range strings.Split(read("diskstats"), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") || strings.HasPrefix(f[2], "dm-") {
			continue
		}
		if _, err := os.Stat("/sys/block/" + f[2]); err != nil {
			continue
		}
		r.read += number(f[5]) * 512
		r.write += number(f[9]) * 512
		r.ioOK = true
	}
	return r
}
