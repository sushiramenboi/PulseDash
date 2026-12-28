// Command pulsecli is the local monitoring and incident investigation client.
package classic

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"pulsedash/internal/collect"
	"pulsedash/internal/config"
	"pulsedash/internal/demo"
	"pulsedash/internal/engine"
	"pulsedash/internal/history"
	"pulsedash/internal/model"
	"pulsedash/internal/tui"
)

const version = "0.2.0"
const help = `PulseCLI   /   local monitoring and 60-second rewind

  pulse classic                       Live host dashboard
  pulse classic demo                  Offline Demo Shop simulation
  pulse classic lab                   Run and inspect an offline HTTP failure
  pulse classic watch [--duration 5m] Stream local JSON alerts until stopped
  pulse classic web URL [URL ...]     Observe HTTP(S) endpoints from this machine
  pulse classic history FILE          List saved windows, newest first
  pulse classic report FILE [--json]  Unique samples across saved windows
  pulse classic replay FILE [--id N]  Open a window offline, default newest
  pulse classic check [--json]        One sample of each enabled source
  pulse classic doctor                Local capability check, no connections
  pulse classic config validate --config FILE
  pulse classic config init           Print starter JSON to stdout
  pulse classic dashboard|system|web|docker|db|logs|incidents|rewind|map

  --record FILE                  New private recording
  --retain 24h                   Recording retention, 1m to 168h
  --config FILE                  Explicit JSON configuration
  --url NAME=URL                 HTTP(S) check, repeatable
  --log NAME=FILE                Follow new lines in a file, repeatable
  --docker                       Read local Docker Desktop (privileged socket)
  --container NAME               Limit Docker monitoring to named containers
  --docker-log NAME              Follow a named container's output
  --postgres / --mysql           Local protocol check, no authentication
  --service NAME                 Filter services and logs
  --demo                         Simulated data only, no connections
  --once                         Print a single terminal frame
  --json                         Snapshot to stdout, no raw log messages
  --no-color                     Disable colors (also respects NO_COLOR)
  --version                      Print version

  A terminal is required for keyboard controls. Press ? for shortcuts.
  Only explicit sources are monitored. No config is loaded automatically.`

type flags []string

func (s *flags) String() string     { return "" }
func (s *flags) Set(x string) error { *s = append(*s, x); return nil }

type options struct {
	file, record string
	duration     time.Duration
	id           int64
	retain       time.Duration
	fixed        model.Timeline
	recorder     *history.Recorder
	command      string
	cfg          config.Config
	ui           tui.View
	once, json   bool
}

func parse(args []string) (options, error) {
	var o options
	var targets, logs, names, dLogs flags
	var path string
	var docker, pg, my, noColor bool
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		o.command = args[0]
		args = args[1:]
	}
	if o.command == "config" && len(args) > 0 {
		o.command += " " + args[0]
		args = args[1:]
	}
	switch o.command {
	case "demo":
		o.ui.Demo = true
	case "lab":
		o.ui.Lab = true
		o.ui.Tab = 6
	case "replay", "history", "report":
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return o, errors.New("provide a local recording filename")
		}
		o.file, args = args[0], args[1:]
		if o.command == "replay" {
			o.ui.Replay = true
			o.ui.Tab = 7
		}
	case "map":
		o.ui.Tab = 8
	case "system", "host":
		o.ui.Tab = 1
	case "web":
		o.ui.Tab = 2
	case "docker":
		o.ui.Tab = 3
		docker = true
	case "db":
		o.ui.Tab = 4
	case "logs":
		o.ui.Tab = 5
	case "incidents":
		o.ui.Tab = 6
	case "rewind":
		o.ui.Tab = 7
	case "watch", "dashboard", "check", "doctor", "config validate", "config init", "":
	default:
		return o, errors.New("unknown command, see --help")
	}
	fs := flag.NewFlagSet("pulsecli", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int64Var(&o.id, "id", 0, "")
	fs.StringVar(&o.record, "record", "", "")
	fs.DurationVar(&o.duration, "duration", 0, "")
	fs.DurationVar(&o.retain, "retain", 24*time.Hour, "")
	fs.StringVar(&path, "config", "", "")
	fs.BoolVar(&o.ui.Demo, "demo", o.ui.Demo, "")
	fs.BoolVar(&o.once, "once", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&docker, "docker", docker, "")
	fs.BoolVar(&pg, "postgres", false, "")
	fs.BoolVar(&my, "mysql", false, "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.StringVar(&o.ui.Service, "service", "", "")
	fs.Var(&targets, "url", "")
	fs.Var(&logs, "log", "")
	fs.Var(&names, "container", "")
	fs.Var(&dLogs, "docker-log", "")
	var urls []string
	allowURLs := o.command == "watch" || o.command == "web" || o.command == "check" || o.command == "dashboard"
	for allowURLs && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		urls = append(urls, args[0])
		args = args[1:]
	}
	if fs.Parse(args) != nil || (!allowURLs && fs.NArg() != 0) {
		return o, errors.New("invalid arguments, see --help")
	}
	urls = append(urls, fs.Args()...)
	if o.duration < 0 || o.duration != 0 && o.command != "watch" || o.command == "watch" && (o.once || o.json) {
		return o, errors.New("watch already streams JSON, use --duration 5m or stop with Ctrl+C")
	}
	if o.id < 0 || o.id != 0 && !o.ui.Replay {
		return o, errors.New("--id selects a replay window")
	}
	if o.retain < time.Minute || o.retain > 7*24*time.Hour || (o.retain != 24*time.Hour && o.record == "") {
		return o, errors.New("use --record with --retain between 1m and 168h")
	}
	if o.record != "" && (o.file != "" || o.command == "doctor" || strings.HasPrefix(o.command, "config")) {
		return o, errors.New("--record requires a live, lab or demo session")
	}
	o.ui.Recording = o.record != ""
	_, plain := os.LookupEnv("NO_COLOR")
	o.ui.Color = !plain && !noColor
	if o.ui.Lab || o.file != "" {
		if o.ui.Demo || path != "" || docker || pg || my || len(logs)+len(targets)+len(names)+len(dLogs) > 0 {
			return o, errors.New("offline lab and history cannot be combined with live or demo sources")
		}
		return o, nil
	}
	if o.command == "config validate" && path == "" {
		return o, errors.New("provide --config FILE")
	}
	if o.command == "demo" {
		o.ui.Demo = true
	}
	if o.ui.Demo {
		if strings.HasPrefix(o.command, "config") || o.command == "doctor" {
			return o, errors.New("demo only supports monitoring commands")
		}
		return o, nil
	}
	if path != "" {
		c, err := config.Read(path)
		if err != nil {
			return o, err
		}
		o.cfg = c
	}
	for _, x := range targets {
		n, u, ok := strings.Cut(x, "=")
		if !ok {
			return o, errors.New("expected --url NAME=URL")
		}
		o.cfg.Targets = append(o.cfg.Targets, config.Target{Name: n, URL: u})
	}
	for _, raw := range urls {
		o.cfg.Targets = append(o.cfg.Targets, config.Target{Name: autoName(raw, o.cfg.Targets), URL: raw})
	}
	for _, x := range logs {
		n, p, ok := strings.Cut(x, "=")
		if !ok {
			return o, errors.New("expected --log NAME=FILE")
		}
		o.cfg.Logs = append(o.cfg.Logs, config.Log{Name: n, Path: p})
	}
	// A single log subscription should not implicitly collect stats from
	// every other container on this machine.
	if !docker && !o.cfg.Docker && len(names) == 0 {
		names = append(names, dLogs...)
	}
	o.cfg.Docker = o.cfg.Docker || docker || len(names)+len(dLogs) > 0
	o.cfg.Containers = append(o.cfg.Containers, names...)
	o.cfg.DockerLogs = append(o.cfg.DockerLogs, dLogs...)
	if pg {
		o.cfg.Databases = append(o.cfg.Databases, config.Database{Name: "postgres", Engine: "postgres"})
	}
	if my {
		o.cfg.Databases = append(o.cfg.Databases, config.Database{Name: "mysql", Engine: "mysql"})
	}
	err := o.cfg.Validate()
	return o, err
}

func check(ctx context.Context, c config.Config) model.Timeline {
	e := engine.New(c.Depends)
	s := collect.Start(ctx, c, true)
	for b := range s.Data {
		e.Apply(b, time.Now())
	}
	e.Tick(time.Now())
	return e.Snapshot()
}

func runOnce(ctx context.Context, o options) int {
	var t model.Timeline
	if len(o.fixed.Frames) > 0 {
		t = o.fixed
	} else if o.ui.Demo {
		t = demo.New(time.Now()).Engine.Snapshot()
	} else {
		t = check(ctx, o.cfg)
	}
	if ctx.Err() != nil {
		return 130
	}
	if err := o.recorder.Save(t, true); err != nil {
		return fail(err)
	}
	f := t.Latest()
	code := 0
	for _, r := range f.Readings {
		if r.State != model.OK {
			code = 1
		}
	}
	if o.json {
		// Only typed readings are exported. No credentials, paths, URLs or log bodies.
		out := struct {
			Mode       string          `json:"mode"`
			Replay     bool            `json:"replay"`
			Incidents  []diagnosis     `json:"incidents,omitempty"`
			Simulation bool            `json:"simulation"`
			At         time.Time       `json:"observed_at"`
			Readings   []model.Reading `json:"readings"`
		}{o.mode(), o.ui.Replay, diagnose(t), o.ui.Demo || o.ui.Lab, f.At, f.Readings}
		if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
			return 2
		}
	} else {
		w, h := tui.Size()
		o.ui.Color = false
		if o.command == "check" {
			if o.ui.Demo {
				fmt.Println("SIMULATION")
			}
			for _, r := range f.Readings {
				if r.Host != nil {
					fmt.Printf("%-18s %-9s CPU %s   RAM %s   Disk %s   ↓ %s   ↑ %s\n", r.Name, r.State, tui.Measure("CPU", f), tui.Measure("RAM", f), tui.Measure("Disk", f), tui.Measure("↓ In", f), tui.Measure("↑ Out", f))
				} else {
					fmt.Printf("%-18s %-9s %s\n", r.Name, r.State, r.Detail)
				}
			}
		} else {
			lines := o.ui.Render(t, w, h)
			fmt.Println(strings.TrimRight(strings.Join(lines[:max(1, len(lines)-1)], "\n"), " \n"))
		}
	}
	if o.command == "check" {
		return code
	}
	return 0
}

func dashboard(ctx context.Context, o options) (result int) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var screen *tui.Screen
	var resize chan os.Signal
	var keys chan string
	var alerts *stream
	if o.command == "watch" {
		alerts = &stream{mode: o.mode(), out: json.NewEncoder(os.Stdout)}
	} else {
		var err error
		screen, err = tui.Open()
		if err != nil {
			return fail(errors.New("terminal unavailable, try --once"))
		}
		defer screen.Close()
		resize = make(chan os.Signal, 1)
		stopResize := tui.NotifyResize(resize)
		defer stopResize()
		keys = make(chan string, 16)
		go tui.Keys(os.Stdin, keys)
	}
	var data, logs <-chan model.Batch
	var scenario *demo.Scenario
	var session *collect.Session
	e := engine.New(o.cfg.Depends)
	if len(o.fixed.Frames) > 0 {
		// Offline playback deliberately has no scheduler.
	} else if o.ui.Demo {
		scenario = demo.New(time.Now())
		e = scenario.Engine
	} else {
		session = collect.Start(ctx, o.cfg, false)
		data = session.Data
		logs = session.Logs
		defer func() {
			cancel()
			select {
			case <-session.Done:
			case <-time.After(200 * time.Millisecond):
			}
		}()
	}
	var updates <-chan time.Time
	t := o.fixed
	if len(t.Frames) == 0 {
		ticks := time.NewTicker(500 * time.Millisecond)
		defer ticks.Stop()
		updates = ticks.C
		t = e.Snapshot()
	}
	if err := o.recorder.Save(t, true); err != nil {
		return fail(err)
	}
	defer func() {
		if err := o.recorder.Save(t, true); err != nil {
			result = fail(err)
		}
	}()
	draw := func() {
		if alerts != nil {
			alerts.write(t)
			if alerts.err != nil {
				cancel()
			}
			return
		}
		w, h := tui.Size()
		screen.Draw(o.ui.Render(t, w, h))
	}
	draw()
	for {
		select {
		case <-ctx.Done():
			if alerts != nil && alerts.err != nil {
				return fail(alerts.err)
			}
			if alerts != nil && scenario == nil {
				e.Tick(time.Now())
				t = e.Snapshot()
				alerts.write(t)
				if alerts.err != nil {
					return fail(alerts.err)
				}
			}
			return 0
		case <-resize:
			draw()
		case key, ok := <-keys:
			if !ok || o.ui.Key(key, t) {
				return 0
			}
			draw()
		case b, ok := <-data:
			if !ok {
				data = nil
				continue
			}
			now := time.Now()
			e.Apply(b, now)
			if len(t.Frames) == 0 && len(b.Readings) > 0 && b.Readings[0].Host != nil {
				e.Tick(now)
				t = e.Snapshot()
				draw()
			}
		case b, ok := <-logs:
			if !ok {
				logs = nil
				continue
			}
			e.Apply(b, time.Now())
		case <-updates:
			now := time.Now()
			if scenario != nil {
				scenario.Next(now)
			} else {
				if lost := session.Lost(); lost > 0 {
					e.Apply(model.Batch{Dropped: lost}, now)
				}
				e.Tick(now)
			}
			t = e.Snapshot()
			if err := o.recorder.Save(t, false); err != nil {
				return fail(err)
			}
			draw()
		}
	}
}

func run(args []string) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") || len(args) > 0 && args[0] == "help" {
		fmt.Println(help)
		return 0
	}
	if slices.Contains(args, "--version") || len(args) > 0 && args[0] == "version" {
		fmt.Println("pulsecli", version, runtime.GOOS, runtime.GOARCH)
		return 0
	}
	o, err := parse(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulsecli:", err)
		return 2
	}
	if !config.ValidFilter(o.ui.Service) {
		fmt.Fprintln(os.Stderr, "Invalid service name")
		return 2
	}
	switch o.command {
	case "config validate":
		fmt.Println("Configuration valid. No connections made.")
		return 0
	case "config init":
		fmt.Println(`{"targets":[{"name":"api","url":"http://127.0.0.1:8000/health"}],"docker":false}`)
		return 0
	case "doctor":
		fmt.Println("PulseCLI", version, runtime.GOOS, runtime.GOARCH)
		fmt.Printf("Interactive terminal  %t\n", tui.Interactive())
		for _, bin := range []string{"psql", "mysql"} {
			_, err := exec.LookPath(bin)
			fmt.Printf("Optional %-12s %t\n", bin, err == nil)
		}
		fmt.Printf("Local Docker socket   %t (presence only)\n", collect.SocketPresent())
		fmt.Printf("Configured  %d web  %d databases  %d logs  docker %t\n", len(o.cfg.Targets), len(o.cfg.Databases), len(o.cfg.Logs), o.cfg.Docker)
		return 0
	}
	if o.command == "report" {
		return showReport(o)
	}
	if o.command == "history" {
		return listHistory(o)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	if o.ui.Lab {
		o.fixed, err = collect.Lab(ctx)
	} else if o.ui.Replay {
		var window history.Window
		window, o.fixed, err = history.Read(o.file, o.id)
		o.ui.Demo = window.Mode == "demo"
		o.ui.Lab = window.Mode == "lab"
	}
	if err != nil {
		return fail(err)
	}
	if o.record != "" {
		o.recorder, err = history.Create(o.record, o.mode(), o.retain)
		if err != nil {
			return fail(err)
		}
		defer o.recorder.Close()
	}
	if o.command == "watch" {
		if o.duration > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, o.duration)
			defer cancel()
		}
		return dashboard(ctx, o)
	}
	if o.once || o.json || o.command == "check" || !tui.Interactive() {
		return runOnce(ctx, o)
	}
	return dashboard(ctx, o)
}

func Run(args []string) int { return run(args) }
