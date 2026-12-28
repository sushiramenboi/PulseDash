# NetScope CLI 0.1.0

See how much data one network interface is moving, jump to its download peak and inspect the measurements behind it. Rewind keeps up to **15 minutes in RAM** while the program runs.

Use `./pulse net` for your computer or `./pulse net demo` for 15 minutes of simulated history. In the main dashboard press **N** for the selected host’s network history. Press **Esc** to return. For a full-size graph, use at least 80 columns and 24 rows.

## Read the dashboard

The header identifies **Local device** or **Demo / simulated**. Each chart scales separately. Bar heights show peak rates within each column. Dots indicate missing history and a thin line indicates measured zero. Rates are decimal bits per second. Totals are decimal bytes.

| Key | Action |
| --- | --- |
| 1 | Live overview |
| 2, ↑ or ↓, Enter | Choose a single interface |
| 3 | Review peaks, usage changes, errors and gaps |
| 9 or Space | Hold the current view while collection continues |
| ← or → | Step five seconds |
| ↑ or ↓ | Step one second during Rewind |
| [ or ] | Cycle through 5 s, 30 s, 1 min, 5 min, 15 min |
| P | Jump to the highest download rate in the visible window |
| L or Escape | Return to live data |
| D or ? | Check capabilities or keyboard help |
| Q or Ctrl-C | Quit and clear history |

Rewind holds a timestamp. Once it ages past the retained data, the cursor follows the oldest available reading. The current time window ends at the cursor. The activity view and summaries exclude future readings. Closing the process erases all history. A separately launched command starts its own session.

## Commands

| Invocation | Result |
| --- | --- |
| `./pulse net doctor` | Local capabilities and reasons for gaps |
| `./pulse net interfaces` | Visible link names, state and current rates |
| `./pulse net --interface en0 --window 5m` | Pin an interface you found in the list |
| `./pulse net --once` | One plain-text dashboard |
| `./pulse net status --json` | Snapshot with scope, time, quality counters and rates |
| `./pulse net bandwidth --interval 250ms --count 20 --json` | Twenty JSON Lines readings |
| `./pulse net summary --duration 10s` | Measure for ten seconds and summarize |
| `./pulse net summary --demo --duration 15m` | Review the complete synthetic session immediately |
| `./pulse net apps --interval 1s` | Ask macOS for the top visible process byte changes |
| `./pulse net apps --demo` | Simulated process report |
| `./pulse net config init` | Print the example settings without creating a file |
| `./pulse net --config examples/netscope.toml` | Run with an explicit configuration |

Place flags after the command. Piping the dashboard prints a single plain snapshot. `--demo` works with the reporting commands. `--json` separates unknown values (`null`) from measured zero. `observed_seconds` is the duration covered by complete samples, which can be shorter than the requested window. The bandwidth command runs until interrupted when count is omitted.

Settings follow a small, strict subset of TOML. Use top-level, double-quoted strings for `interface`, `interval` and `window`, and a boolean `color`. Intervals range from 250 ms to 2 s. Windows range from 5 s to 15 min. Command flags override `NETSCOPE_INTERFACE`, `NETSCOPE_INTERVAL` and `NO_COLOR`, which override the explicit file. Demo uses synthetic links regardless of the configured live interface.

## What the numbers mean

- NetScope selects the active default-route interface when it can identify it. Otherwise it prefers a running, non-loopback link. It pins that choice. If the link disappears, choose another with **2**. A VPN, a split route or a container can change which link carries a particular transfer.
- Totals include local network traffic visible on that interface. They cannot identify the bandwidth used by other household devices, the available speed of your ISP plan, visited pages or causes of slowdowns.
- The experimental `apps` command alone requests process names and byte counters from the built-in macOS `nettop` utility with name resolution disabled. It compares two readings across visible interfaces. New, exited, ambiguous or reset processes are omitted. Short-lived activity can be missed. If permission is denied, the command reports missing data. The dashboard works independently.
- NetScope performs no active checks, host discovery, DNS lookups, packet captures, automatic router configuration or remote reporting. It has no background service or history database. Shell redirection and terminal scrollback can retain output you choose to print. Review names and timestamps before sharing.

## How it works

1. `internal/netprobe/source` reads macOS 64-bit interface counters from `NET_RT_IFLIST2` and checks the local routing table every five seconds. Linux reads the local namespace's interface counters. The demo feeds the same data model. The collector owns its lifecycle and writes to a bounded eight-frame queue.
2. `internal/netprobe/stream` computes a rate as eight times the byte difference divided by actual elapsed seconds. Subtracting cumulative counters before conversion preserves small changes on busy links. Counter decreases, source changes and long gaps invalidate that interval. Duplicate timestamps are ignored. A major disagreement between the wall and monotonic clocks starts a fresh segment.
3. Each tracked interface owns a fixed circular buffer. One slot is reserved for the pinned interface, with up to 32 histories in total. Insertion is amortized O(1) per series. Memory is O(links × samples per window), with about 1,800 samples per active link at the default 500 ms. Reviewing a window is O(samples scanned). Short bursts survive chart downsampling through per-column maxima.
4. After 30 s of valid data, a change flag requires at least one second above three times a recent exponentially weighted average and above 5 Mb/s inbound or 2 Mb/s outbound. The moving average has a 20 s time constant. A 30 s cooldown limits repeated flags. These are simple descriptive rules. They establish neither a cause nor malicious intent.
5. `internal/netprobe/ui` renders changed rows using terminal controls and restores the screen on exit. `internal/netcmd` handles CLI output and cancellation. `internal/config` validates settings. The application uses the Go standard library and has no third-party Go module dependencies.
