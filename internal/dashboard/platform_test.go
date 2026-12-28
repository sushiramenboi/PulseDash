package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pulsedash/internal/config"
	"pulsedash/internal/model"
)

func TestServerPathIndependentOfClient(t *testing.T) {
	for _, tc := range []struct {
		os, root string
		valid    bool
	}{
		{"auto", `C:\Users\Lab Files`, true}, {"windows", "D:/Apps", true}, {"windows", "/", true},
		{"linux", "/srv/data", true}, {"macos", "/Users/observer", true},
		{"windows", "/srv", false}, {"linux", `C:\Windows`, false},
		{"windows", `\\fileserver\share`, false}, {"windows", `C:relative`, false},
		{"windows", `C:\cache\..\outside`, false}, {"windows", `C:\file:stream`, false},
		{"auto", "//lab/share", false}, {"freebsd", "/", false},
	} {
		p := Profile{Name: "Server", SSH: "test.invalid", Platform: tc.os, Directory: tc.root}
		if err := p.validate("/"); (err == nil) != tc.valid {
			t.Fatalf("%s %q: %v", tc.os, tc.root, err)
		}
		if tc.os == "macos" && p.Platform != "darwin" {
			t.Fatal("missing OS normalization")
		}
	}
	p := Profile{Name: "Server", SSH: "test.invalid", Platform: "windows", Checks: config.Config{Logs: []config.Log{{Name: "app", Path: `C:\log\app.log`}}}}
	if err := p.validate("/"); err != nil {
		t.Fatal(err)
	}
	p.Checks.Logs[0].Path = "/var/app.log"
	if err := p.validate("/"); err == nil {
		t.Fatal("expected path conflict")
	}
}

func TestWindowsProbeAndProfileIsolation(t *testing.T) {
	p := Profile{Name: "Lab", SSH: "ssh.invalid", Platform: "windows", Directory: `D:\Files\user's test`, IdentityFile: "~/private-key",
		Checks: config.Config{Targets: []config.Target{{Name: "app", URL: "https://observer.invalid/"}}}}
	if err := p.validate("/"); err != nil {
		t.Fatal(err)
	}
	cmd := remoteCmd(context.Background(), p, "files", filepath.Join("base", "nested"), action{}, true)
	line := strings.Join(cmd.Args, " ")
	if !strings.HasSuffix(line, "powershell.exe -NoLogo -NoProfile -NonInteractive -Command -") || strings.Contains(line, p.Directory) {
		t.Fatal(line)
	}
	body := script(p, "files", filepath.Join("base", "nested"), action{}, true)
	for _, value := range []string{"__PROFILE__", p.Directory, p.IdentityFile, "observer.invalid", p.SSH} {
		if strings.Contains(body, value) {
			t.Fatalf("leaked client field %s", value)
		}
	}
	_, raw, found := strings.Cut(body, "FromBase64String('")
	if !found || !strings.HasSuffix(strings.ReplaceAll(body, "\r", ""), "\n\n") {
		t.Fatal("invalid PowerShell framing")
	}
	data, err := base64.StdEncoding.DecodeString(strings.Split(raw, "'")[0])
	var cfg struct{ Root, Rel, Mode string }
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Root != p.Directory || cfg.Rel != "base/nested" || cfg.Mode != "files" {
		t.Fatal(cfg, err)
	}
	if strings.Contains(string(data), "observer.invalid") || strings.Contains(string(data), "private-key") {
		t.Fatal("unexpected config projection")
	}
}

func TestWindowsFleetStatus(t *testing.T) {
	p := Profile{Name: "Lab", SSH: "test.invalid", Directory: "/", Services: []string{"W32Time"}}
	n := newNode(p, false)
	n.remoteData(remoteSample{Platform: "windows", SystemDrive: "E:", Host: &model.Host{MemoryTotal: 100}, Info: extra{OS: "Windows"}}, sampleTime)
	n.files.Rel = "Folder A/logs"
	if n.filePath() != `E:\Folder A\logs` || n.profile.Platform != "windows" {
		t.Fatal(n.filePath(), n.profile)
	}
	op := action{Kind: "service", ID: "W32Time", Verb: "restart"}
	if !allowedAction(n.profile, op) {
		t.Fatal("configured Windows service not available")
	}
	n.profile.Platform = "darwin"
	if allowedAction(n.profile, op) {
		t.Fatal("macOS service management is read only")
	}
	form := newForm(login{Name: "Lab", SSH: "test.invalid", Platform: "windows"}, true)
	l, err := form.value()
	if err != nil || l.Platform != "windows" {
		t.Fatal(l, err)
	}
	form.field = 11
	form.key("right")
	l, err = form.value()
	if err != nil || l.Platform != "auto" {
		t.Fatal(l, err)
	}
}

func TestSingleConnectionHandoff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an isolated Unix shell to stand in for the Windows OpenSSH client")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("TRACE", filepath.Join(dir, "trace"))
	const stub = `#!/bin/sh
echo open >> "$TRACE"
/bin/cat >/dev/null
printf '%s\n' '{"Platform":"windows","Info":{"OS":"Windows"},"Host":{"memory_total_bytes":4096}}'
printf '%s\n' '{"Platform":"windows","Info":{"OS":"Windows"},"Host":{"memory_total_bytes":8192}}'
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, release, err := openInteractiveStream(ctx, Profile{Name: "PC", SSH: "lab.invalid", Platform: "windows"})
	defer release()
	if err != nil {
		t.Fatal(err)
	}
	var got []uint64
	errText := session(ctx, p, func(u update) bool { got = append(got, u.remote.Host.MemoryTotal); return true }, true)
	if errText != "" || len(got) != 2 || got[0] != 4096 || got[1] != 8192 {
		t.Fatal(errText, got)
	}
	trace, _ := os.ReadFile(os.Getenv("TRACE"))
	if string(trace) != "open\n" {
		t.Fatal("opened another login")
	}
}
