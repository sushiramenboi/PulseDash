package netcmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
)

func TestFlags(t *testing.T) {
	t.Setenv("NETSCOPE_INTERVAL", "1s")
	t.Setenv("NETSCOPE_INTERFACE", "en9")
	o, err := parse([]string{"demo", "--interval", "250ms", "--window", "15m"})
	if err != nil || !o.demo || o.Interval != 250*time.Millisecond || o.Interface != "" {
		t.Fatal(o, err)
	}
	for _, a := range [][]string{{"bandwidth", "--count", "-1"}, {"status", "--interval", "0s"}, {"summary", "--duration", "25m"}, {"doesnotexist"}, {"--interface", "bad\nname"}} {
		if _, err := parse(a); err == nil {
			t.Fatalf("accepted %v", a)
		}
	}
}

func TestJSONUsesNullForUnknown(t *testing.T) {
	m := stream.New(time.Second, "")
	d := &source.Demo{Start: time.Unix(100, 0)}
	m.Add(d.Sample(d.Start))
	var b bytes.Buffer
	if err := writeJSON(&b, "status", d.Info(), m, time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`"simulated":true`, `"download_mbps":null`, `"upload_mbps":null`, `"totals":null`} {
		if !strings.Contains(b.String(), fragment) {
			t.Fatal(b.String())
		}
	}
	m.Add(d.Sample(d.Start.Add(time.Second)))
	b.Reset()
	if err := writeJSON(&b, "interfaces", d.Info(), m, time.Minute); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Interfaces []reading
		Totals     map[string]float64
		Scope      string
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scope != "simulated-interface" || len(got.Interfaces) != 3 || got.Interfaces[2].Down != nil || got.Totals["rx_bytes"] <= 0 {
		t.Fatal(got)
	}
}
