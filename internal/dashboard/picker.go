package dashboard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"pulsedash/internal/tui"
)

type pickItem struct {
	text, kind string
	login      login
}
type picker struct {
	book    *serverBook
	items   []pickItem
	index   int
	status  string
	form    *loginForm
	confirm bool
	color   paint
}

func (m *picker) refresh(selectName string) {
	m.items = []pickItem{{text: hostname(), kind: "This computer"}}
	for _, p := range m.book.profiles() {
		l := login{Platform: p.Platform, Name: p.Name, SSH: p.SSH}
		kind := "SSH config"
		for _, v := range m.book.Saved {
			if v.Name == p.Name {
				kind = "Saved"
				l = v
				break
			}
		}
		m.items = append(m.items, pickItem{text: p.Name, kind: kind, login: l})
	}
	m.items = append(m.items, pickItem{text: "+ Add server", kind: "New SSH login"})
	if len(m.book.Saved) > 0 {
		m.items = append(m.items, pickItem{text: "Monitor all saved", kind: fmt.Sprintf("Local + %d saved", len(m.book.Saved))})
	}
	m.items = append(m.items, pickItem{text: "Demo", kind: "Offline"})
	m.index = max(0, min(m.index, len(m.items)-1))
	for i, v := range m.items {
		if v.text == selectName {
			m.index = i
		}
	}
}

type loginForm struct {
	old    string
	field  int
	fields []string
}

var fieldLabels = []string{"Server name", "Host / SSH alias", "Username", "SSH port", "Authentication", "Identity file", "Docker", "Services & DBs", "File root", "Website / API", "Save profile", "Server OS", "Test connection", "Connect"}
var switches = map[int][]string{
	4: {"auto", "key", "password"}, 6: {"auto", "user", "system", "off"}, 7: {"auto", "off"}, 10: {"yes", "no"}, 11: {"auto", "macos", "linux", "windows"},
}
var examples = map[int]string{0: "my-server", 1: "name, IP or alias", 2: "from SSH config", 3: "SSH config or 22", 5: "SSH config or ~/…", 8: "system root", 9: "optional URL from this computer"}

func newForm(l login, edit bool) *loginForm {
	var user string
	host := l.SSH
	if u, h, ok := strings.Cut(host, "@"); ok {
		host = h
		user = u
	}
	f := &loginForm{fields: []string{l.Name, host, user, "", l.Auth, l.IdentityFile, l.DockerEngine, "auto", l.Directory, l.URL, "yes", l.Platform, "", ""}}
	if l.Platform == "" {
		f.fields[11] = "auto"
	} else if l.Platform == "darwin" {
		f.fields[11] = "macos"
	}
	if l.Auth == "" {
		f.fields[4] = "auto"
	}
	if l.DockerEngine == "" {
		f.fields[6] = "auto"
	}
	if l.Discovery == "services" || l.Discovery == "off" {
		f.fields[6] = "off"
	}
	if l.Discovery == "docker" || l.Discovery == "off" {
		f.fields[7] = "off"
	}
	if l.Port != 0 {
		f.fields[3] = strconv.Itoa(l.Port)
	}
	if edit {
		f.old = l.Name
	}
	return f
}
func (f *loginForm) value() (login, error) {
	v := f.fields
	l := login{Platform: v[11], Name: strings.TrimSpace(v[0]), SSH: strings.TrimSpace(v[1]), Auth: v[4], IdentityFile: strings.TrimSpace(v[5]), Directory: strings.TrimSpace(v[8]), URL: strings.TrimSpace(v[9]), DockerEngine: v[6], Discovery: "auto"}
	if l.SSH == "" {
		return l, errors.New("host is required")
	}
	if v[2] != "" {
		l.SSH = strings.TrimSpace(v[2]) + "@" + l.SSH
	}
	if l.Name == "" {
		l.Name = strings.TrimSpace(v[1])
		if _, name, ok := strings.Cut(l.Name, "@"); ok {
			l.Name = name
		}
	}
	if v[3] != "" {
		port, e := strconv.Atoi(v[3])
		if e != nil || port < 1 || port > 65535 {
			return l, errors.New("SSH port must be 1 to 65535")
		}
		l.Port = port
	}
	if v[6] == "off" {
		l.DockerEngine = ""
		l.Discovery = "services"
	}
	if v[7] == "off" {
		if v[6] == "off" {
			l.Discovery = "off"
		} else {
			l.Discovery = "docker"
		}
	}
	return l, l.validate()
}
func (f *loginForm) key(k string) string {
	i := f.field
	step := func(n int) { f.field = (i + n + len(f.fields)) % len(f.fields) }
	cycling := switches[i]
	switch k {
	case "esc":
		return "cancel"
	case "up":
		step(-1)
	case "down", "\t":
		step(1)
	case "\r", "\n":
		if i == 12 {
			return "test"
		}
		if i == 13 {
			return "open"
		}
		step(1)
	case "\x14":
		return "test"
	case "\x13":
		return "open"
	default:
		if len(cycling) > 0 {
			if k == " " || k == "left" || k == "right" {
				n := 1
				if k == "left" {
					n = -1
				}
				f.fields[i] = cycling[(slices.Index(cycling, f.fields[i])+n+len(cycling))%len(cycling)]
			}
		} else if i < 11 {
			v := f.fields[i]
			if k == "\x15" {
				v = ""
			} else if k == "\x7f" || k == "\b" {
				_, size := utf8.DecodeLastRuneInString(v)
				v = v[:len(v)-size]
			} else if r, z := utf8.DecodeRuneInString(k); len(k) == z && unicode.IsPrint(r) && len(v) < 1024 {
				v += k
			}
			f.fields[i] = v
		}
	}
	return ""
}
func (m *picker) render(w, h int) []string {
	w = min(w-1, 140)
	h = min(42, h)
	if w < 55 || h < 14 {
		return []string{fit("PulseDash · resize to 56×14 or larger · Ctrl-C quit", w)}
	}
	c := m.color
	pw := min(w, 90)
	pad := strings.Repeat(" ", (w-pw)/2)
	name := "Connect to a server"
	note := "Select a host to start monitoring."
	keys := " ↑↓ Choose   Enter Connect   N Add   E Edit   D Forget   T Test   Q Quit"
	if pw < 74 {
		keys = " ↑↓ Move  ↵ Open  N Add  E Edit  D Forget  T Test  Q Quit"
	}
	sub := " SSH config entries are read-only · E saves a copy"
	var rows []string
	pos := m.index
	if m.form != nil {
		name = "SSH sign in"
		note = "OpenSSH will prompt for credentials in your terminal."
		sub = " Ctrl-U Clear field   Ctrl-T Test   Ctrl-S Connect"
		keys = " ↑↓ Fields   ← → Options   Enter Next   Esc Cancel"
		pos = m.form.field
		for i, label := range fieldLabels {
			v := m.form.fields[i]
			if i >= 12 {
				v = "↵"
			} else if switches[i] != nil {
				v = "‹ " + v + " ›"
			} else if v == "" {
				v = examples[i]
			} else if i == pos {
				for width(v) > pw-29 {
					_, n := utf8.DecodeRuneInString(v)
					v = v[n:]
				}
				v += "▏"
			}
			rows = append(rows, fit(label, 20)+v)
		}
	} else {
		for _, item := range m.items {
			rows = append(rows, pair(item.text, item.kind, pw-6))
		}
		cur := m.items[pos]
		if cur.login.SSH != "" {
			sub = " " + cur.login.SSH + "   ·   " + cur.kind
		}
		if m.confirm {
			note = "Forget " + cur.text + " from PulseDash?"
			keys = " Y Confirm   Esc Cancel"
			sub = " Your OpenSSH configuration will stay unchanged."
		}
	}
	size := min(len(rows), h-8)
	first := max(0, min(len(rows)-size, pos-size/2))
	var body []string
	for i := first; i < first+size; i++ {
		s := rows[i]
		if i == pos {
			s = c.highlight(s, pw-4)
		} else if !c {
			s = " " + s
		} else {
			s = "  " + s
		}
		body = append(body, s)
	}
	out := []string{c.fg(badge, " PulseDash ") + "  " + c.fg(cyan, name), " " + note}
	title := "Hosts"
	if m.form != nil {
		title = "Connection settings"
	}
	if size < len(rows) {
		title += fmt.Sprintf("  %d/%d", pos+1, len(rows))
	}
	out = append(out, c.box(pw, size+2, title, body, false)...)
	out = append(out, c.fg(muted, sub), c.fg(amber, " "+m.status), c.fg(mint, keys))
	for i, s := range out {
		out[i] = pad + fit(s, pw)
		if c {
			out[i] = base + out[i] + "\033[0m"
		}
	}
	return append(make([]string, max(0, (h-len(out))/3)), out...)
}

func (m *picker) choose(ctx context.Context, baseOpts options) (options, bool, error) {
	screen, e := tui.OpenTimed()
	if e != nil {
		return baseOpts, false, e
	}
	defer func() {
		if screen != nil {
			screen.Close()
		}
	}()
	var pending string
	var b [128]byte
	for ctx.Err() == nil {
		w, h := tui.Size()
		screen.Draw(m.render(w, h))
		n, e := tui.ReadTimed(b[:])
		if e == syscall.EINTR {
			continue
		}
		if e != nil {
			return baseOpts, false, e
		}
	input:
		for _, key := range decode(&pending, b[:n]) {
			if key == "\x03" || key == "\x04" {
				return baseOpts, false, nil
			}
			if w < 56 || h < 14 {
				continue
			}
			m.status = ""
			cur := m.items[m.index]
			var l login
			var test bool
			if m.confirm {
				m.confirm = false
				if key == "Y" {
					if e = m.book.change(cur.text, nil); e != nil {
						m.status = e.Error()
					} else {
						m.refresh("")
						m.status = "Saved profile removed"
					}
				}
				break input
			}
			if m.form != nil {
				event := m.form.key(key)
				if event == "cancel" {
					m.form = nil
					break input
				}
				if event == "" {
					continue
				}
				test = event == "test"
				l, e = m.form.value()
				if e != nil {
					m.status = e.Error()
					break input
				}
				if !test && m.form.fields[10] == "yes" {
					if e = m.book.change(m.form.old, &l); e != nil {
						m.status = e.Error()
						break input
					}
					m.form.old = l.Name
					m.refresh(l.Name)
				}
			} else {
				switch strings.ToLower(key) {
				case "q", "esc":
					return baseOpts, false, nil
				case "up", "k":
					m.index = (m.index + len(m.items) - 1) % len(m.items)
					continue
				case "down", "j", "\t":
					m.index = (m.index + 1) % len(m.items)
					continue
				case "n", "+":
					m.form = newForm(login{}, false)
					break input
				case "d":
					if cur.kind == "Saved" {
						m.confirm = true
					} else {
						m.status = "Only saved profiles can be removed"
					}
					break input
				case "e":
					if cur.login.SSH != "" {
						m.form = newForm(cur.login, cur.kind == "Saved")
					}
					break input
				case "t":
					if cur.login.SSH == "" {
						m.status = "Choose an SSH profile"
						continue
					}
					test = true
				case "\r", "\n", "right":
				default:
					continue
				}
				l = cur.login
				if l.SSH == "" {
					switch cur.kind {
					case "New SSH login":
						m.form = newForm(login{}, false)
						break input
					case "Offline":
						demo, _ := parse([]string{"demo"})
						demo.color = baseOpts.color
						demo.picker = true
						return demo, true, nil
					case "This computer":
						return baseOpts, true, nil
					default:
						o := baseOpts
						o.hosts = slices.Clone(baseOpts.hosts)
						for _, item := range m.book.Saved {
							o.hosts = append(o.hosts, item.profile())
						}
						return o, true, nil
					}
				}
			}
			p := l.profile()
			if e = p.validate(string(filepath.Separator)); e != nil {
				m.status = e.Error()
				break input
			}
			if test {
				screen.Close()
				screen = nil
				target, release, err := signIn(ctx, p)
				release()
				m.status = "SSH ready · " + displayPlatform(target.Platform)
				if err != nil {
					m.status = err.Error()
				}
				screen, e = tui.OpenTimed()
				if e != nil {
					return baseOpts, false, e
				}
				break input
			}
			o := baseOpts
			o.hosts = []Profile{p}
			m.form = nil
			return o, true, nil
		}
	}
	return baseOpts, false, nil
}
