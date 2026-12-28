package dashboard

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

//go:embed probe.ps1
var windowsProbe string

func displayPlatform(platform string) string {
	switch platform {
	case "darwin", "macos":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return "Automatic"
}
func runtimeLabel(platform string) string {
	if platform == "windows" {
		return "Windows PowerShell 5.1 and CIM"
	}
	return "Python 3.8+"
}

func collectorCommand(p Profile) []string {
	if p.Platform == "windows" {
		return []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "-"}
	}
	return []string{"python3", "-I", "-B", "-u", "-"}
}

// cmd expands %OS%, PowerShell expands $env:OS, and a Unix shell leaves
// neither Windows marker. Only constants appear in the remote command line.
const platformQuery = "echo PulseDash-%OS%-$env:OS"
const unixTest = `import os,sys
if sys.version_info<(3,8):
    print("python-old")
elif sys.platform.startswith("linux") and os.access("/proc/stat",os.R_OK):
    print("pulse-linux")
elif sys.platform=="darwin":
    print("pulse-darwin")
else:
    print("unsupported")
`
const windowsTest = "if ($PSVersionTable.PSVersion -ge [version]'5.1' -and (Get-CimInstance Win32_OperatingSystem -ErrorAction Stop).TotalVisibleMemorySize) { Write-Output 'pulse-windows' }\r\n\r\n"

func loginCommand(parent context.Context, p Profile, interactive bool, command []string, body string) (string, error) {
	limit := 15 * time.Second
	if interactive {
		limit = 2 * time.Minute
	}
	ctx, stop := context.WithTimeout(parent, limit)
	defer stop()
	args := sshArgs(p, true)
	if interactive {
		args = append(connectionArgs(p, true), p.SSH)
	}
	c := exec.CommandContext(ctx, "ssh", append(args, command...)...)
	if interactive {
		c.Stderr = os.Stderr
		c.Stdin = os.Stdin
	}
	if body != "" {
		c.Stdin = strings.NewReader(body)
	}
	data, err := output(c)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("OpenSSH client unavailable")
		}
		var failure *exec.ExitError
		if errors.As(err, &failure) && failure.ExitCode() != 255 && body != "" {
			return "", fmt.Errorf("server needs %s", runtimeLabel(p.Platform))
		}
		if ctx.Err() != nil {
			return "", errors.New("SSH timed out")
		}
		return "", errors.New("SSH unavailable · check host key and credentials")
	}
	return strings.TrimSpace(string(data)), nil
}
func detectFamily(ctx context.Context, p Profile, interactive bool) (Profile, error) {
	reply, e := loginCommand(ctx, p, interactive, []string{platformQuery}, "")
	if e != nil {
		return p, e
	}
	if !strings.HasPrefix(reply, "PulseDash-") {
		return p, errors.New("unexpected SSH login output · set Server OS explicitly")
	}
	if strings.Contains(strings.ToUpper(reply), "WINDOWS_NT") {
		p.Platform = "windows"
	}
	return p, nil
}

func detectPlatform(ctx context.Context, p Profile, interactive bool) (Profile, error) {
	expected := p.Platform
	if expected == "" {
		var err error
		p, err = detectFamily(ctx, p, interactive)
		if err != nil {
			return p, err
		}
		// Subsequent checks use the private multiplexed connection on Unix.
		interactive = interactive && runtime.GOOS == "windows"
	}
	input := unixTest
	if p.Platform == "windows" {
		input = windowsTest
	}
	reply, e := loginCommand(ctx, p, interactive, collectorCommand(p), input)
	if e != nil {
		return p, e
	}
	switch reply {
	case "pulse-linux":
		p.Platform = "linux"
	case "pulse-darwin":
		p.Platform = "darwin"
	case "pulse-windows":
		p.Platform = "windows"
	default:
		return p, fmt.Errorf("check %s and host permissions", runtimeLabel(p.Platform))
	}
	if expected != "" && expected != p.Platform {
		return p, errors.New("selected Server OS does not match host")
	}
	return p, p.validate("/")
}

// Native Windows OpenSSH does not need a Unix control socket. Start its
// streaming process while the console is available and keep that exact
// authenticated process after switching into dashboard mode.
type liveSSH struct {
	ctx     context.Context
	cancel  context.CancelFunc
	command *exec.Cmd
	scanner *bufio.Scanner
	first   *remoteSample
}

func (s *liveSSH) stop() {
	s.cancel()
	if s.command.ProcessState == nil {
		_ = s.command.Wait()
	}
}
func startSSH(parent context.Context, p Profile, once, interactive bool) (*liveSSH, error) {
	ctx, cancel := context.WithCancel(parent)
	c := remoteCmd(ctx, p, "sample", ".", action{}, once)
	if interactive {
		args := append(connectionArgs(p, true), p.SSH)
		c.Args = append([]string{"ssh"}, append(args, collectorCommand(p)...)...)
		c.Stderr = os.Stderr
	}
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 4096), 2<<20)
	return &liveSSH{ctx: ctx, cancel: cancel, command: c, scanner: scan}, nil
}
func openInteractiveStream(ctx context.Context, p Profile) (Profile, func(), error) {
	noop := func() {}
	fmt.Fprintf(os.Stderr, "\nPulseDash  ·  Sign in to %s  ·  %s\n", p.Name, p.SSH)
	expected := p.Platform
	if expected == "" {
		var err error
		p, err = detectFamily(ctx, p, true)
		if err != nil {
			return p, noop, err
		}
	}
	live, err := startSSH(ctx, p, false, true)
	if err != nil {
		return p, noop, errors.New("OpenSSH client unavailable")
	}
	timeout := time.AfterFunc(2*time.Minute, live.cancel)
	defer timeout.Stop()
	var v remoteSample
	if !live.scanner.Scan() || json.Unmarshal(live.scanner.Bytes(), &v) != nil || v.Host == nil || v.Host.MemoryTotal == 0 {
		live.stop()
		return p, noop, fmt.Errorf("SSH failed · check login and %s", runtimeLabel(p.Platform))
	}
	if v.Platform != "linux" && v.Platform != "darwin" && v.Platform != "windows" || expected != "" && v.Platform != expected {
		live.stop()
		return p, noop, errors.New("unexpected server OS")
	}
	p.Platform = v.Platform
	if err = p.validate("/"); err != nil {
		live.stop()
		return p, noop, err
	}
	live.first = &v
	p.live = live
	return p, live.cancel, nil
}

// Native Windows performance counters supply host and per-interface readings.
// The same PowerShell helper used over SSH provides optional Windows details.
func windowsLocal(parent context.Context, p Profile, mode string) remoteSample {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	remote := Profile{Platform: "windows", Services: p.Services, Discovery: p.Discovery, Ping: p.Ping}
	args := collectorCommand(remote)
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Stdin = strings.NewReader(script(remote, mode, ".", action{}, true))
	data, err := output(c)
	var v remoteSample
	if err == nil {
		if mode == "ping" {
			var result reach
			if json.Unmarshal(data, &result) == nil {
				v.Ping = &result
				return v
			}
		} else if json.Unmarshal(data, &v) == nil && v.Info.OS != "" {
			return v
		}
	}
	empty := []listener{}
	return remoteSample{Info: extra{OS: "Windows", Cores: runtime.NumCPU(), Connections: -1}, Listeners: &empty, ListenerIssue: "PowerShell metrics unavailable"}
}
