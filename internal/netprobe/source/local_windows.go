package source

import (
	"context"
	"pulsedash/internal/host"
	"time"
)

// Local uses the same 64-bit adapter readings as the Windows host sampler.
type Local struct{}

func (*Local) Info() Info   { return Info{Name: "Windows · GetIfEntry2"} }
func (*Local) Close() error { return nil }
func (*Local) Read(ctx context.Context) Frame {
	f := Frame{At: time.Now(), Err: ctx.Err()}
	if f.Err != nil {
		return f
	}
	adapters, err := host.WindowsAdapters()
	if err != nil {
		f.Err = err
		return f
	}
	for _, a := range adapters {
		if !ValidName(a.Name) {
			continue
		}
		f.Links = append(f.Links, Link{Name: a.Name, Index: a.Index, Up: a.Up, Loopback: a.Loopback, RX: a.RX, TX: a.TX, InErrors: a.InErrors, OutErrors: a.OutErrors})
	}
	if len(f.Links) == 0 {
		f.Err = ErrUnavailable
	}
	Sort(f.Links)
	return f
}
