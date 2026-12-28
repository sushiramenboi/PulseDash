package source

import (
	"encoding/binary"
	"syscall"
	"testing"
)

func TestDarwin64Counters(t *testing.T) {
	b := make([]byte, 180)
	le := binary.LittleEndian
	le.PutUint16(b, 180)
	b[2] = syscall.RTM_VERSION
	b[3] = syscall.RTM_IFINFO2
	le.PutUint32(b[8:], syscall.IFF_RUNNING|syscall.IFF_UP)
	le.PutUint16(b[12:], 6)
	le.PutUint64(b[96:], 1<<40)
	le.PutUint64(b[104:], 1<<42)
	le.PutUint64(b[64:], 12)
	le.PutUint64(b[80:], 7)
	b[160] = 20
	b[161] = syscall.AF_LINK
	b[165] = 3
	copy(b[168:], "en6")
	links, err := parseLinks(b, 6)
	if err != nil || len(links) != 1 {
		t.Fatal(err)
	}
	got := links[0]
	if !got.Primary || !got.Up || got.Name != "en6" || got.RX != 1<<40 || got.TX != 1<<42 || got.InErrors != 12 || got.OutErrors != 7 {
		t.Fatal(got)
	}
	for i := 0; i < len(b); i++ {
		if _, err := parseLinks(b[:i], 6); err == nil {
			t.Fatal("truncated header accepted")
		}
	}
	b[165] = 55
	if _, err := parseLinks(b, 6); err == nil {
		t.Fatal("malformed sockaddr accepted")
	}
}
func FuzzParseLinks(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{4, 0, 5, 18})
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = parseLinks(b, 1); _ = defaultIndex(b) })
}

func TestDefaultRouteUnalignedAndMasked(t *testing.T) {
	const header = syscall.SizeofRtMsghdr
	rt := make([]byte, header+16+16+4)
	le := binary.LittleEndian
	le.PutUint16(rt, uint16(len(rt)))
	rt[2] = syscall.RTM_VERSION
	rt[3] = syscall.RTM_GET
	le.PutUint16(rt[4:], 13)
	le.PutUint32(rt[8:], syscall.RTF_UP|syscall.RTF_GATEWAY)
	le.PutUint32(rt[12:], syscall.RTA_DST|syscall.RTA_GATEWAY|syscall.RTA_NETMASK)
	rt[header] = 16
	rt[header+1] = syscall.AF_INET
	rt[header+16] = 16
	if got := defaultIndex(append([]byte{4, 0, 0, 0}, rt...)); got != 13 {
		t.Fatal(got)
	}
	for i := 0; i < len(rt); i++ {
		if defaultIndex(rt[:i]) != 0 {
			t.Fatalf("accepted %d bytes", i)
		}
	}
	rt = append(rt, 0, 0, 0, 0)
	le.PutUint16(rt, uint16(len(rt)))
	rt[header+32] = 8
	rt[header+36] = 0x80 // split VPN 0/1 is not a default
	if defaultIndex(rt) != 0 {
		t.Fatal("mistook split route for default")
	}
	rt[header+36] = 0
	le.PutUint32(rt[8:], syscall.RTF_UP|syscall.RTF_IFSCOPE)
	if defaultIndex(rt) != 0 {
		t.Fatal("accepted scoped route")
	}
}
