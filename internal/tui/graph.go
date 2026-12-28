package tui

import (
	"fmt"
	"pulsedash/internal/model"
	"runtime"
	"slices"
	"strings"
)

func (p *page) hostLabel() string {
	if p.Demo {
		return "Simulated host"
	}
	if p.Lab {
		return "HTTP lab · no host samples"
	}
	if p.Replay {
		return "Recorded host"
	}
	if runtime.GOOS == "darwin" {
		return "Local host · this Mac"
	}
	return "Local host · this machine"
}

func graphNodes(t model.Timeline) []string {
	all := map[string]bool{}
	for k, children := range t.Depends {
		all[k] = true
		for _, n := range children {
			all[n] = true
		}
	}
	for _, r := range t.Latest().Readings {
		if r.Kind != "system" && r.Kind != "file" {
			all[r.Name] = true
		}
	}
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
func (v *View) focusMap(t model.Timeline, name string) {
	v.Tab = 8
	v.detail = ""
	v.index = max(0, slices.Index(graphNodes(t), name))
}
func (p *page) graph() {
	nodes := graphNodes(p.t)
	if len(nodes) == 0 {
		p.title("Dependency map", "no services")
		p.line("Add a URL or define depends_on in a config file.")
		return
	}
	focus := nodes[p.index]
	f := p.t.Latest()
	p.title("Dependency map", fmt.Sprintf("%d / %d  ·  consumer → dependency", p.index+1, len(nodes)))
	p.line(p.paint(muted, "Select a service to see direct links and affected callers."))
	if len(p.t.Depends) == 0 {
		p.line(p.paint(amber, "No links declared. Set depends_on in your config."))
	}
	var callers []string
	rows := max(1, p.room()-5)
	start := max(0, min(len(nodes)-rows, p.index-rows/2))
	observed := make(map[string]model.Reading)
	for _, r := range f.Readings {
		observed[r.Name] = r
	}
	for i, name := range nodes {
		children := p.t.Depends[name]
		if slices.Contains(children, focus) {
			callers = append(callers, name)
		}
		if i < start || i >= start+rows {
			continue
		}
		state := p.paint(muted, "—")
		if r, ok := observed[name]; ok {
			state = p.state(r.State)
		}
		link := p.paint(muted, "·")
		if len(children) > 0 {
			link = p.paint(cyan, "→ ") + strings.Join(children, ", ")
		}
		p.choice(pad(name, min(26, p.width/3))+pad(state, 10)+link, name == focus)
	}
	p.line("")
	note := "unobserved"
	if r, ok := observed[focus]; ok {
		note = p.state(r.State) + "  " + r.Detail
	}
	p.title(focus, note)
	list := func(names []string) string {
		if len(names) == 0 {
			return "none declared"
		}
		return strings.Join(names, ", ")
	}
	p.line("Depends on  " + list(p.t.Depends[focus]))
	p.line("Used by     " + list(callers))
	p.line(p.paint(muted, "—  No direct sample. Mapping a link never starts a check."))
}
