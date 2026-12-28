//go:build darwin || linux || windows

package source

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveCounterRead(t *testing.T) {
	if os.Getenv("NETSCOPE_TEST_LIVE") != "1" {
		t.Skip("opt in with NETSCOPE_TEST_LIVE=1")
	}
	c := new(Local)
	defer c.Close()
	a := c.Read(context.Background())
	if a.Err != nil || len(a.Links) == 0 {
		t.Fatalf("first read: %v", a.Err)
	}
	time.Sleep(300 * time.Millisecond)
	b := c.Read(context.Background())
	if b.Err != nil || len(b.Links) == 0 {
		t.Fatalf("second read: %v", b.Err)
	}
	first := a.Links[0]
	second := b.Links[0]
	t.Logf("links=%d primary=%t up=%t nonzero=%t increased=%t", len(a.Links), first.Primary, first.Up, first.RX+first.TX > 0, second.RX > first.RX || second.TX > first.TX)
	if first.Name == second.Name && (second.RX < first.RX || second.TX < first.TX) {
		t.Error("counters decreased")
	}
}
