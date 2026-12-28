package source

import (
	"context"
	"testing"
	"time"
)

func TestOrderAndNames(t *testing.T) {
	a := []Link{{Name: "lo0", Up: true, Loopback: true}, {Name: "en0", Up: true}, {Name: "utun9", Up: true, Primary: true}}
	Sort(a)
	if a[0].Name != "utun9" || a[2].Name != "lo0" {
		t.Fatal(a)
	}
	if ValidName("\x1b]52;bad") || ValidName("test\nbad") || !ValidName("en0.10") {
		t.Fatal("name validation")
	}
}

type probe struct{ closed chan struct{} }

func (*probe) Info() Info                 { return Info{} }
func (*probe) Read(context.Context) Frame { return Frame{At: time.Now()} }
func (p *probe) Close() error             { close(p.closed); return nil }
func TestCancellationWhenQueueFull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &probe{make(chan struct{})}
	ch := Stream(ctx, c, time.Millisecond)
	expiry := time.After(time.Second)
	for len(ch) < cap(ch) {
		select {
		case <-expiry:
			cancel()
			t.Fatal("stream never started")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case <-c.closed:
	case <-time.After(time.Second):
		t.Fatal("collector did not close")
	}
	if cap(ch) > 8 {
		t.Fatal("queue not bounded")
	}
}

func TestDemoIncludesEarlierBursts(t *testing.T) {
	d := &Demo{Start: time.Unix(10000, 0)}
	in, out := false, false
	var rx, tx uint64
	for i := -600; i <= -510; i++ {
		l := d.Sample(d.Start.Add(time.Duration(i) * time.Second)).Links[0]
		if l.RX < rx || l.TX < tx {
			t.Fatal("decreasing counters")
		}
		in = in || l.RX-rx > 2500000
		out = out || l.TX-tx > 625000
		rx, tx = l.RX, l.TX
	}
	if !in || !out || !d.Info().Simulated {
		t.Fatal("demo did not contain both spikes")
	}
}
