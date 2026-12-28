package dashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"pulsedash/internal/netprobe/source"
	netui "pulsedash/internal/netprobe/ui"
	"pulsedash/internal/tui"
	"runtime"
	"strings"
	"time"
)

type effect int

const (
	none effect = iota
	quit
	shell
	transfer
	selectHost
)

func (a *app) notice(s string) {
	a.status = clean(s)
	a.until = time.Now().Add(5 * time.Second)
}
func (a *app) goTo(page int) {
	a.status = ""
	a.page = page
	a.row = 0
	if page == 0 {
		a.row = a.selected
	}
	a.pending = nil
	a.frozen = nil
}
func (a *app) investigate(tab int, key, filter string) {
	n := a.current()
	v := &tui.View{Tab: tab, Service: filter, Demo: a.o.demo, Color: a.o.color, HostLabel: n.name()}
	if key != "" {
		v.Key(key, n.tl)
	}
	a.classic = v
}
func (a *app) openNet() {
	n := a.current()
	a.network = &netui.View{M: n.net, Info: source.Info{Name: n.name(), Simulated: n.demo}, HostLabel: n.name(), Window: time.Minute, Color: a.o.color}
}
func (a *app) navigate(ctx context.Context, rel string, ch chan<- update) {
	if a.frozen != nil {
		a.notice("Press P to resume browsing")
		return
	}
	n := a.current()
	if rel == "" || !filepath.IsLocal(rel) {
		return
	}
	if n.files.Problem == "Loading…" {
		return
	}
	n.wanted = rel
	a.row = 0
	if n.demo {
		n.files = demoFiles(n.profile, rel)
		return
	}
	n.files = listing{Rel: rel, Problem: "Loading…"}
	p := n.profile
	send := sendTo(ctx, a.selected, ch)
	go func() { l := browse(ctx, p, rel); send(update{dir: &l}) }()
}
func (a *app) enter(ctx context.Context, ch chan<- update) {
	n := a.current()
	switch a.page {
	case 0:
		a.selected = min(a.row, len(a.nodes)-1)
		a.goTo(1)
	case 1:
		a.goTo(a.focus)
	case 2:
		a.investigate(1, "", "")
	case 3:
		if a.row < len(n.net.Links) && n.net.Select(n.net.Links[a.row].Name) {
			a.notice("Monitoring " + n.net.Selected)
		} else {
			a.openNet()
		}
	case 4, 5, 6:
		kind := map[int]string{4: "docker", 5: "web", 6: "db"}[a.page]
		tab := map[int]int{4: 3, 5: 2, 6: 4}[a.page]
		list := n.readings(kind)
		if a.row < len(list) {
			a.investigate(tab, "\r", list[a.row].Name)
		} else {
			choices := n.suggested(kind)
			if idx := a.row - len(list); idx >= 0 && idx < len(choices) {
				a.configure(choices[idx])
			} else {
				a.notice("No matching source to inspect")
			}
		}
	case 7:
		if a.row < len(n.extra.Services) {
			s := n.extra.Services[a.row]
			a.notice(s.Name + " · " + s.State)
			return
		}
		pos := a.row - len(n.extra.Services)
		if pos >= 0 && pos < len(n.extra.Processes) {
			p := n.extra.Processes[pos]
			a.notice(fmt.Sprintf("PID %d · %s · %.1f%% CPU · %s resident", p.PID, p.Name, p.CPU, humanBytes(p.Memory)))
		}
	case 8:
		idx := len(n.tl.Events) - 1 - a.row
		if idx >= 0 {
			a.investigate(5, "", n.tl.Events[idx].Source)
		}
	case 9:
		if child := relativeChild(n.files, a.row); child != "" {
			a.navigate(ctx, child, ch)
		} else if a.row < len(n.files.Entries) {
			e := n.files.Entries[a.row]
			a.notice(fmt.Sprintf("%s  %d bytes  %s · metadata only", e.Name, e.Size, e.Mode))
		}
	case 10:
		a.goTo(1)
	}
}
func (a *app) request(verb string) {
	if a.o.demo || !a.o.allow || a.frozen != nil || a.busy {
		a.notice("Read only · live changes require --allow-actions and confirmation")
		return
	}
	n := a.current()
	var v action
	if a.page == 4 {
		list := n.readings("docker")
		if a.row < len(list) && list[a.row].Container != nil {
			r := list[a.row]
			v = action{"docker", r.Container.ID, strings.TrimPrefix(r.Name, "docker/"), verb}
		}
	}
	if a.page == 7 && a.row < len(n.extra.Services) {
		s := n.extra.Services[a.row]
		v = action{"service", s.Name, s.Name, verb}
	}
	if !allowedAction(n.profile, v) || n.fault != "" {
		a.notice("Select an available Docker container or configured service")
		return
	}
	if len(v.Name)+len(n.name())+45 > func() int { w, _ := tui.Size(); return w }() {
		a.notice("Widen the terminal to display the complete action")
		return
	}
	a.armed = false
	a.pending = &v
}
func (a *app) confirm(ctx context.Context, ch chan<- update) {
	v := *a.pending
	a.pending = nil
	p := a.current().profile
	if !a.o.allow || a.o.demo || a.busy || a.frozen != nil || !allowedAction(p, v) {
		return
	}
	if v.Kind == "docker" {
		for _, r := range a.current().readings("docker") {
			if r.Container != nil && r.Container.ID == v.ID {
				p.engineTag = r.Container.Engine
				break
			}
		}
		if p.engineTag == "" {
			a.notice("Docker selection changed")
			return
		}
	}
	a.busy = true
	a.notice("Waiting for " + p.Name + "…")
	send := sendTo(ctx, a.selected, ch)
	go func() {
		msg := v.Verb + " " + v.Name + " on " + p.Name
		if err := perform(ctx, p, v); err != nil {
			msg = "Unconfirmed · " + msg
		} else {
			msg = "Completed · " + msg
		}
		send(update{result: msg})
	}()
}
func (a *app) key(ctx context.Context, key string, ch chan<- update) effect {
	if key == "\x03" || key == "\x04" {
		return quit
	}
	if a.check != nil {
		a.checkKey(ctx, key, ch)
		return none
	}
	if a.classic != nil {
		if key == "esc" {
			a.classic = nil
		} else if a.classic.Key(key, a.current().tl) {
			return quit
		}
		return none
	}
	if a.network != nil {
		if key == "esc" {
			a.network = nil
		} else if a.network.Key(key) {
			return quit
		}
		return none
	}
	lower := strings.ToLower(key)
	if lower == "q" {
		return quit
	}
	if a.pending != nil {
		if key == "Y" && a.armed && a.current().fault == "" {
			a.confirm(ctx, ch)
		} else {
			a.pending = nil
			a.notice("Cancelled")
		}
		return none
	}
	a.status = ""
	switch lower {
	case "esc", "1":
		a.goTo(1)
	case "2", "3", "4", "5", "6", "7", "8", "9":
		a.goTo(int(lower[0] - '0'))
	case "?":
		if a.page == 10 {
			a.goTo(1)
		} else {
			a.goTo(10)
		}
	case "s":
		if a.o.picker || !a.o.demo {
			if a.busy {
				a.notice("Wait for the pending action")
				return none
			}
			return selectHost
		}
		a.selected = (a.selected + 1) % len(a.nodes)
		a.goTo(1)
	case "a":
		if a.page == 0 {
			a.goTo(1)
		} else {
			a.goTo(0)
		}
	case "p", " ":
		if a.page == 0 || a.page == 10 {
			return none
		}
		if a.frozen == nil {
			snapshot := *a.nodes[a.selected]
			snapshot.net = snapshot.net.Frozen()
			a.frozen = &snapshot
		} else {
			a.frozen = nil
		}
	case "i":
		a.investigate(6, "", "")
	case "g":
		a.investigate(8, "", "")
	case "r":
		a.investigate(7, "7", "")
	case "/":
		a.investigate(5, "/", "")
	case "n":
		a.openNet()
	case "t", "f":
		if a.page == 0 || a.page == 10 {
			a.notice("Select a host first")
			return none
		}
		if a.o.demo || a.frozen != nil {
			a.notice("Demo and paused views cannot open sessions")
			return none
		}
		if lower == "f" {
			if a.current().profile.SSH == "" {
				a.notice("SFTP needs an SSH profile")
				return none
			}
			return transfer
		}
		return shell
	case "u":
		if a.page == 9 {
			a.navigate(ctx, a.current().wanted, ch)
		}
	case "left", "\x7f", "\b":
		if a.page == 9 && a.current().wanted != "." {
			a.navigate(ctx, filepath.Dir(a.current().wanted), ch)
		} else {
			a.goTo(1)
		}
	case "up", "k", "down", "j", "\t":
		step := 1
		if lower == "up" || lower == "k" {
			step = -1
		}
		if a.page == 1 {
			a.focus = 2 + (a.focus-2+step+8)%8
		} else {
			a.row = max(0, a.row+step)
			if a.page == 0 {
				a.row = min(a.row, len(a.nodes)-1)
			}
		}
	case "\r", "\n", "right":
		a.enter(ctx, ch)
	case "+", "-", "x":
		a.request(map[string]string{"+": "start", "-": "stop", "x": "restart"}[lower])
	}
	return none
}
func child(ctx context.Context, p Profile, e effect) error {
	var cmd *exec.Cmd
	if e == transfer {
		cmd = exec.CommandContext(ctx, "sftp", sshArgs(p, false)...)
	} else if p.SSH != "" {
		cmd = exec.CommandContext(ctx, "ssh", sshArgs(p, false)...)
	} else {
		sh := os.Getenv("SHELL")
		if !filepath.IsAbs(sh) {
			sh = "/bin/sh"
		}
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile")
		} else {
			cmd = exec.CommandContext(ctx, sh, "-i")
		}
		cmd.Dir = p.Directory
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
