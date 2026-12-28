package dashboard

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/host"
	"pulsedash/internal/netprobe/source"
)

// Native Windows verification never connects to SSH, Docker or a database.
// The actual PowerShell transport is exercised entirely on the test computer.
func TestWindowsNativeCollectors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	var sampler host.Sampler
	if r := sampler.Sample(); r.Host == nil || r.Host.MemoryTotal == 0 || r.Host.DiskTotal == 0 {
		t.Fatal("Win32 memory or disk counter missing")
	}
	local := new(source.Local)
	if f := local.Read(ctx); f.Err != nil || len(f.Links) == 0 {
		t.Fatal("network counters unavailable", f.Err)
	}
	p := Profile{Name: "PC", Platform: "windows", Directory: t.TempDir(), Discovery: "off"}
	args := collectorCommand(p)
	run := func(input string) []byte {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Stdin = strings.NewReader(input)
		data, err := cmd.Output()
		if err != nil {
			t.Fatal("PowerShell failed", err)
		}
		return data
	}
	if strings.TrimSpace(string(run(windowsTest))) != "pulse-windows" {
		t.Fatal("failed CIM preflight")
	}
	var sample remoteSample
	data := run(script(p, "sample", ".", action{}, true))
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal("PowerShell response", err)
	}
	if sample.Platform != "windows" || sample.Host == nil || sample.Host.MemoryTotal == 0 || sample.DockerChecked || sample.Dir == nil || sample.Dir.Problem != "" {
		t.Fatal("incomplete Windows sample")
	}
	var dir listing
	if err := json.Unmarshal(run(script(p, "files", "..", action{}, true)), &dir); err != nil || dir.Problem == "" {
		t.Fatal("invalid directory not rejected")
	}
}
