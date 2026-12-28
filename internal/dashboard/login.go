package dashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func connectionArgs(p Profile, signin bool) []string {
	path := p.control
	if path == "" {
		path = "none"
	}
	args := []string{"-oForwardAgent=no", "-oClearAllForwardings=yes", "-oForwardX11=no", "-oPermitLocalCommand=no", "-oConnectTimeout=7", "-oUpdateHostKeys=no", "-oServerAliveInterval=6", "-oServerAliveCountMax=2"}
	if runtime.GOOS != "windows" {
		args = append(args, "-oControlPath="+path)
	}
	if p.Port != 0 {
		args = append(args, "-oPort="+strconv.Itoa(p.Port))
	}
	if p.IdentityFile != "" {
		key := p.IdentityFile
		if strings.HasPrefix(key, "~/") {
			home, _ := os.UserHomeDir()
			key = filepath.Join(home, key[2:])
		}
		args = append(args, "-oIdentitiesOnly=yes", "-i", key)
	}
	if p.Auth == "key" {
		args = append(args, "-oPreferredAuthentications=publickey")
	}
	if p.Auth == "password" {
		args = append(args, "-oPreferredAuthentications=keyboard-interactive,password")
	}
	if signin {
		args = append(args, "-oStrictHostKeyChecking=ask", "-oBatchMode=no", "-T")
		if runtime.GOOS != "windows" {
			args = append(args, "-oControlMaster=yes", "-oControlPersist=60")
		}
	} else {
		args = append(args, "-oStrictHostKeyChecking=yes")
		if runtime.GOOS != "windows" {
			args = append(args, "-oControlMaster=no")
		}
	}
	return args
}
func sshArgs(p Profile, batch bool) []string {
	args := connectionArgs(p, false)
	if batch {
		args = append(args, "-oBatchMode=yes", "-T")
	}
	return append(args, p.SSH)
}

// Suspend the TUI before this call. Only OpenSSH reads the real terminal.
// The transient, private control socket lets the collector reuse that login.
func signIn(ctx context.Context, p Profile) (Profile, func(), error) {
	noop := func() {}
	if p.SSH == "" {
		return p, noop, nil
	}
	if e := p.validate("/"); e != nil {
		return p, noop, e
	}
	fmt.Fprintf(os.Stderr, "\nPulseDash  ·  Sign in to %s  ·  %s\n", p.Name, p.SSH)
	if runtime.GOOS == "windows" {
		v, e := detectPlatform(ctx, p, true)
		return v, noop, e
	}
	dir, e := os.MkdirTemp("/tmp", "pulse-ssh-")
	if e != nil {
		return p, noop, errors.New("cannot create private SSH session directory")
	}
	p.control = filepath.Join(dir, "ctl")
	release := func() {
		defer os.RemoveAll(dir)
		if _, err := os.Lstat(p.control); err != nil {
			return
		}
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = exec.CommandContext(stop, "ssh", "-S", p.control, "-O", "exit", p.SSH).Run()
	}
	p, e = detectPlatform(ctx, p, true)
	return p, release, e
}
