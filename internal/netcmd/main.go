// NetScope is a local, read-only interface monitor. Nothing is written to disk.
package netcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"pulsedash/internal/netprobe/config"
	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/stream"
	"pulsedash/internal/netprobe/ui"
)

const version = "0.1.0"
const help = `NETSCOPE    Local network monitor

  pulse net                         Live dashboard (snapshot if piped)
  pulse net demo                    Offline example with 15 min of history
  pulse net doctor                  Check coverage and data availability
  pulse net apps                    Top visible macOS processes (opt-in)
  pulse net interfaces              List local links and current rates
  pulse net status --json           Machine-readable sample
  pulse net bandwidth --count 10    Stream rates (default until Ctrl-C)
  pulse net summary --duration 5s   Collect and summarize a new session
  pulse net config init             Print a sample TOML configuration
  pulse net version                 Show the version

Options follow the command.
  --interface NAME  Pin one interface, e.g. en0 (default auto)
  --interval TIME   Time between samples, 250ms to 2s (default 500ms)
  --window TIME     Visible time range, 5s to 15m (default 1m)
  --config PATH     Read an explicit configuration file
  --demo            Use simulated counters with any view
  --once            Print a single dashboard or rate sample
  --json            Print JSON, or JSON Lines with bandwidth
  --no-color        Disable terminal colors

Press 9 to rewind, P to inspect a peak, L for live, ? for help, Q to quit.
History belongs to the running session. Closing it clears the last 15 min.
No active probes, router access, resolution of names or packet capture.`

type options struct {
	config.Options
	command          string
	demo, json, once bool
	count            int
	duration         time.Duration
}

func parse(args []string) (options, error) {
	o := options{Options: config.Default(), command: "dashboard"}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		o.command, args = args[0], args[1:]
	}
	switch o.command {
	case "help":
		return o, flag.ErrHelp
	case "version", "config":
		return o, nil
	case "demo":
		o.demo = true
	case "dashboard", "apps", "interfaces", "status", "bandwidth", "summary", "doctor":
	default:
		return o, fmt.Errorf("unknown command %q. Run netscope --help", o.command)
	}
	fs := flag.NewFlagSet("netscope", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var path string
	noColor := fs.Bool("no-color", false, "plain output")
	fs.StringVar(&path, "config", "", "explicit config")
	nic := fs.String("interface", "", "interface")
	interval := fs.Duration("interval", 0, "sampling interval")
	window := fs.Duration("window", 0, "display window")
	fs.BoolVar(&o.json, "json", false, "JSON")
	fs.BoolVar(&o.once, "once", false, "snapshot")
	fs.BoolVar(&o.demo, "demo", o.demo, "simulated source")
	if o.command == "bandwidth" {
		fs.IntVar(&o.count, "count", 0, "number of results")
	}
	if o.command == "summary" {
		fs.DurationVar(&o.duration, "duration", 5*time.Second, "measurement time")
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if path != "" {
		if err := o.File(path); err != nil {
			return o, err
		}
	}
	if err := o.Environment(); err != nil {
		return o, err
	}
	named := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { named[f.Name] = true })
	if named["interval"] {
		o.Interval = *interval
	}
	if named["window"] {
		o.Window = *window
	}
	if named["interface"] {
		o.Interface = *nic
	}
	if o.command == "apps" && (named["interface"] || named["window"]) {
		return o, errors.New("apps covers visible processes across interfaces. Only --interval controls sampling")
	}
	if o.command == "demo" {
		o.demo = true
	}
	if o.demo && !named["interface"] {
		o.Interface = "auto"
	}
	if *noColor {
		o.Color = false
	}
	if err := o.Validate(); err != nil {
		return o, err
	}
	if o.count < 0 {
		return o, errors.New("count cannot be negative")
	}
	if o.command == "summary" && (o.duration < o.Interval || o.duration > stream.History) {
		return o, errors.New("duration must be at least one sample and at most 15m")
	}
	if o.Interface == "auto" {
		o.Interface = ""
	}
	return o, nil
}

func run(ctx context.Context, args []string) error {
	o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Println(help)
		return nil
	}
	if err != nil {
		return err
	}
	switch o.command {
	case "apps":
		return apps(ctx, o)
	case "version":
		fmt.Println("netscope", version)
		return nil
	case "config":
		if len(args) != 2 || args[1] != "init" {
			return errors.New("use netscope config init to print an example")
		}
		fmt.Print(config.Example)
		return nil
	}
	var c source.Collector = &source.Local{}
	m := stream.New(o.Interval, o.Interface)
	if o.demo {
		d := &source.Demo{Start: time.Now()}
		c = d
		for i := int(stream.History / o.Interval); i > 0; i-- {
			m.Add(d.Sample(d.Start.Add(-time.Duration(i) * o.Interval)))
		}
	}
	info := c.Info()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	frames := source.Stream(ctx, c, o.Interval)
	first, ok := <-frames
	if !ok {
		return nil
	}
	m.Add(first)
	if o.Interface != "" && first.Err == nil {
		found := false
		for _, l := range first.Links {
			if l.Name == o.Interface {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("interface %q not found. Run netscope interfaces", o.Interface)
		}
	}
	view := ui.View{M: m, Info: info, Window: o.Window, Color: o.Color}
	dashboard := o.command == "dashboard" || o.command == "demo"
	if dashboard && !o.once && !o.json && ui.Interactive() {
		return view.Run(ctx, frames)
	}
	emitted := 0
	for {
		if !o.demo || emitted > 0 {
			f, ok := <-frames
			if !ok || ctx.Err() != nil {
				return nil
			}
			m.Add(f)
		}
		window := o.Window
		if o.command == "summary" {
			if !o.demo && m.At.Sub(first.At) < o.duration {
				continue
			}
			if o.demo {
				window = o.duration
			} else {
				window = min(stream.History, m.At.Sub(first.At))
			}
		}
		if o.json {
			if err := writeJSON(os.Stdout, o.command, info, m, window); err != nil {
				return err
			}
		} else if dashboard {
			view.Color = false
			for _, line := range view.Render(96, 24) {
				fmt.Println(strings.TrimRight(line, " "))
			}
		} else {
			writeText(o.command, info, m, window)
		}
		emitted++
		if o.command != "bandwidth" || o.once || o.count > 0 && emitted >= o.count {
			if m.LastErr != nil {
				return fmt.Errorf("counter read failed: %w", m.LastErr)
			}
			if m.Current() == nil && o.command != "interfaces" && o.command != "doctor" {
				return errors.New("no active interface. Run netscope interfaces")
			}
			return nil
		}
	}
}

func Run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer stop()
	if err := run(ctx, args); err != nil {
		fmt.Fprintln(os.Stderr, "netscope:", err)
		return 1
	}
	return 0
}
