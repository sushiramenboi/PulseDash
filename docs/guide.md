# PulseDash user guide

PulseDash 1.2.0 is a keyboard-driven monitoring dashboard for macOS, Linux and Windows. It can show local readings, connect to a remote computer over SSH, or compare several hosts in the same session. The dashboard includes resource history, network rates, Docker, website and API checks, PostgreSQL and MySQL, processes, services, logs and file metadata.

## Install on Linux or macOS

Run this line in Bash or Zsh to install or update PulseDash for your account.

```sh
curl -fsSL --retry 3 https://github.com/sushiramenboi/PulseDash/releases/latest/download/install.sh | sh && export PATH="$HOME/.local/bin:$PATH"
```

Run `pulse` from any directory, or use `pulse local` to start monitoring immediately. Docker is optional. For the examples below, use `pulse` in place of `./pulse` after installing.

The [installer](../install.sh) uses curl and either `sha256sum` or `shasum`. It checks the executable against the SHA-256 pinned in the installer before moving it into `~/.local/bin/pulse`. The adjacent `.pulsedash.sha256` file identifies managed installations for updates. The installer stops if it finds an unrelated `pulse` command.

The final `export` makes the command available in your current terminal. If needed, the installer adds a PATH entry to `.zshrc` for Zsh, or to `.bashrc` and the active login profile for Bash. If you manage shell settings with symlinks or use another shell, add `~/.local/bin` to PATH in your own configuration.

To uninstall, remove `~/.local/bin/pulse` and `~/.local/bin/.pulsedash.sha256`. Saved server profiles stay in place. If no other tools use that directory, you can also remove the two lines beginning with the `# PulseDash user bin` comment from the shell files the installer listed.

## Run the portable ZIP

Download [the all-platforms ZIP](https://github.com/sushiramenboi/PulseDash/releases/latest), extract the whole archive and open a terminal in the extracted `PulseDash` folder. The launcher selects the binary for this computer.

| System | Start the dashboard | Standalone executable inside the ZIP |
| --- | --- | --- |
| macOS 13+ on Apple silicon or Intel | `./pulse` or double-click **Start.command** | `bin/macos/pulse` |
| Linux x64 | `./pulse` | `bin/linux-x64/pulse` |
| Linux ARM64 | `./pulse` | `bin/linux-arm64/pulse` |
| Windows x64 | `.\pulse.cmd` | `bin\windows-x64\pulse.exe` |
| Windows ARM64 | `.\pulse.cmd` | `bin\windows-arm64\pulse.exe` |

You can copy just the matching executable. All remote collectors are embedded. Use a modern interactive terminal. On Windows use Windows Terminal or a console with virtual terminal support. On Linux, if extraction removed execute permissions, run `chmod +x pulse bin/linux-*/pulse`. The Mac executable is locally signed and has no Developer ID notarization. The Windows builds have no publisher signature.

In the examples below, replace `./pulse` with `.\pulse.cmd` when using the Windows bundle. If using the standalone Windows executable, use `.\pulse.exe`.

Choose **This computer** for local readings. The selector also shows saved servers and the literal Host names found in your local OpenSSH config. Highlight one with **↑↓** and press **Enter**. No connections start while the list is displayed. Press **S** in the live dashboard to return to the selector.

```sh
./pulse
./pulse local
./pulse servers
./pulse demo
```

The cyan title bar and double outline show which panel has focus. Use **Tab** to switch panels, **↑↓** to move the highlight and **Enter** to inspect a row. In plain text, thick bars mark the ends of the selected row. Press **Q** to quit.

The grid fits an 80 × 24 terminal. At 132 × 36 it shows additional Docker and network details. Compact mode needs at least 60 × 16.

## Connect over SSH

Each machine you want to monitor needs an SSH server that you already have permission to access. The computer running PulseDash needs the `ssh` client and optionally `sftp`. The dashboard runs its collector through standard input. It does not install PulseDash on the target.

| Remote system | Required for SSH monitoring | Sources |
| --- | --- | --- |
| macOS | `python3` version 3.8 or later on the SSH login's PATH | Mach counters, macOS network interfaces, launchd, Docker sockets |
| Linux | `python3` version 3.8 or later and readable `/proc` | Kernel counters, network interfaces, optional systemd, Docker sockets |
| Windows | Windows PowerShell 5.1, `powershell.exe` on PATH and permission to read CIM | Windows performance counters, services, adapters, local Docker named pipes |

1. Select an existing SSH alias or press **N** to add one. Enter a short name and the host, IP address or SSH alias. Fill in the username and port if needed. Blank values use OpenSSH defaults.
2. Use **Tab** or **↑↓** to navigate and **←→** to change options. Choose **auto**, **key** or **password** for authentication. A key path is optional. **Ctrl-U** clears a field.
3. Leave **Server OS** on **auto** to detect the host. You can choose **macos**, **linux** or **windows** if the login shell uses custom startup messages. For a file root, use an absolute path on the selected machine. Examples include `/Users`, `/srv` and `D:\Shared Files`. The default is the system drive root on Windows and `/` on Unix.
4. Select **Test connection** or press **Ctrl-T** to check your login and the remote runtime without saving. Verify an unfamiliar host fingerprint before accepting it.
5. Set **Save profile** to **no** for a one-time visit. Otherwise, **Connect** or **Ctrl-S** saves the settings before opening the session. OpenSSH handles passwords and passphrases. The profile stores a key path if specified and never stores key contents or passwords.

For best results with a Windows **client**, use an SSH key available to OpenSSH or an SSH agent. Automatic detection and streaming can prompt separately for passwords. Choosing **Server OS** skips the detection login. Background reconnects, folder navigation, additional service checks and confirmed actions open separate non-interactive connections on Windows. macOS and Linux clients reuse the login over a private session socket.

From the selector, **T** tests, **E** edits and **D** followed by uppercase **Y** forgets a saved entry. Editing an OpenSSH alias saves a PulseDash copy. Your SSH configuration stays unchanged. The default profile file is `~/.config/pulsedash/servers.json`, or `$XDG_CONFIG_HOME/pulsedash/servers.json` when configured. On macOS and Linux it is created with owner-only permissions. On Windows it inherits permissions from your profile directory. **Monitor all saved** connects to the local machine and up to 11 saved servers. Other SSH aliases remain idle.

To sign in directly, replace `linux.example` with your alias or a saved name. Use `connect` if a name overlaps a command. The last example opens a session with both this computer and a remote host.

```sh
./pulse linux.example
./pulse connect linux.example
./pulse --ssh Linux-Lab=linux.example
```

## See how the panels work together

Open `./pulse demo`. The Ubuntu-Demo Docker panel shows an exited n8n container. The log has the exit code. Press **4** to select a container, then **Enter** to inspect it. **Esc** returns from the investigation. Press **1** for the overview, **A** to compare hosts, then **↓** and **Enter** to see MacBook. All demo names, measurements, prompts and events are synthetic. Demo mode disables sessions and changes.

| Key | Action |
| --- | --- |
| **1** | Return to overview |
| **2** / **3** | System history / network and interface selection |
| **4** / **5** / **6** | Containers / websites and APIs / PostgreSQL and MySQL |
| **7** / **8** / **9** | Processes and services / logs and alerts / files |
| **A** / **S** | Compare hosts in this session / return to the selector. In standalone demo mode, S cycles hosts |
| **Tab**, **↑↓**, **Enter** | Move focus or selection and inspect |
| **P** or **Space** | Freeze or resume the current view while collection continues |
| **I**, **R**, **G**, **/** | Open incidents, rewind, the dependency map or log search |
| **N** | Open NetScope for this host. Use **P** for a peak and **[ ]** to change range |
| **T** / **F** | Open a local shell or SSH session / open OpenSSH SFTP for a remote host |
| **←** / **U** in Files | Parent directory / refresh the listing |
| **?**, **Esc**, **Q** | Help, return, quit |

The investigation and NetScope screens have their own shortcuts. Use **Esc** to leave them. In an opened shell, SSH session or SFTP client, use `exit` to return.

## What PulseDash detects

By default, PulseDash reads Docker inventory and local listening ports on each monitored host. It uses the selected account’s permissions. It never scans a network range or starts Docker. Press a number to open the corresponding panel.

| Panel | What to look for |
| --- | --- |
| **4** Docker | Running and stopped containers, health and published ports. A mapping such as `8888→8000` means host port 8888 reaches container port 8000. |
| **5** Websites and APIs | Possible HTTP or HTTPS endpoints based on processes, ports and containers. Select one and press **Enter**. Edit the path, for example `/health`. **Tab** changes HTTP or HTTPS. Press **Enter** again to start a GET check. |
| **6** Databases | PostgreSQL and MySQL-compatible services, including published ports that differ from their standard ports. Press **Enter** twice to start a protocol greeting check. This check uses no SQL or login. |

A **Suggested** service is a guess. Discovery cannot determine your application's health route. No HTTP or database probe is sent to a suggestion until you confirm it. A confirmed check runs on the selected host's loopback interface every 30 seconds until you leave that session. **Esc** cancels the prompt. An **Internal** container port, an address-specific **Bound** listener or a **Process** without a known port needs a separately configured reachable target.

Docker automatic selection checks common user and system Unix sockets, including rootless Docker, Docker Desktop and Colima. On Windows it checks the local Docker Desktop Linux and Windows engine pipes and `docker_engine`. It uses the first accessible engine with matching containers and falls back to an accessible empty engine. Change **Docker** to **user** or **system** in the profile to restrict that choice. A missing socket, denied access and an empty engine have different messages. Only engines visible to the selected account are eligible. The remote Docker CLI is optional for listing containers and is used for CPU and memory statistics.

Use `--no-discovery` to skip automatic inventory. Explicit checks remain active. In a fleet profile, `discovery` accepts `auto`, `docker`, `services` or `off`. The `docker_engine` setting accepts `auto`, `user` or `system`. Older profiles with an explicit `checks.docker` value of `false` keep Docker disabled unless you specify a discovery mode.

## Configure ongoing checks

The optional **Website / API** profile field, `--url` and fleet HTTP targets run from the computer that launched PulseDash. Use an address that computer can reach. To check a remote loopback-only API, start a suggested check on **5**. An HTTP 401, 403 or 429 response is distinct from a connection failure. Keep credentials out of URLs and JSON. Only configure endpoints you have permission to monitor.

Local flags apply to this computer. The file panel starts in the current directory, lists up to 256 entries per directory, skips symlink navigation and reads metadata only. Use log flags for explicit log content. Use `--ping HOST` to enable ICMP measurements. Network history uses byte counters and stores no packet contents.

```sh
./pulse --dir "$HOME"
./pulse dashboard https://example.org
./pulse --url api=http://127.0.0.1:8000/health --postgres
./pulse --container api --docker-log api --log backend=./app.log
./pulse --config examples/services.local.example.json
./pulse --once
./pulse --json
./pulse --help
```

Use `./pulse doctor` and `./pulse net doctor` for local diagnostics. The `--postgres` and `--mysql` flags check loopback protocol readiness. Database session counts require authenticated access.

### Monitor a fleet

For a mix of operating systems, see `examples/mixed.example.json`. SSH profiles accept `platform` values of `auto`, `macos`, `linux` and `windows`. Use forward slashes or double backslashes in JSON Windows paths.

Copy `examples/auto.example.json` to `fleet.local.json` and replace `linux.example` with a trusted SSH alias. Adjust the local directory relative to the new file. The first two commands validate and list the profiles offline. The last one opens connections.

```sh
./pulse validate --fleet fleet.local.json
./pulse servers --fleet fleet.local.json
./pulse --fleet fleet.local.json --host Linux-Lab
```

**Every profile in a loaded fleet is monitored.** The `--host` option selects the initial view. Fleet and snapshot modes use non-interactive SSH and need a verified host key and working key-based access. No fleet file loads automatically.

See `examples/fleet.example.json` for explicit services, URLs, database ports and dependencies. The local-only example is `examples/mac.example.json`. Remote logs and directory paths must be absolute. Use `docker_logs` only on a local profile. For database session counts on a Unix host, the database client there must already have read access. The Windows SSH collector checks database greetings only. Remote profiles reject `password_env`.

### Actions and scope

Dashboard monitoring is read-only by default. To enable container and configured Linux or Windows service controls, add `--allow-actions`, select the item on **4** or **7**, and press **+** to start, **-** to stop or **X** to restart. Review the host and target before pressing uppercase **Y** to confirm. **Esc** cancels. macOS launchd services are view-only. The dashboard never uses sudo. Docker socket access itself can grant high privileges.

Shell and SFTP sessions are separate, interactive programs with the login's normal permissions. They can modify files even when dashboard actions are disabled. The file panel’s directory limit applies only to the metadata browser. No shell or SFTP session starts automatically.

## Investigate an incident

The dashboard retains about a minute of system and application history and up to 15 minutes of network history in memory. Use the bundled PulseCLI commands for a local recording, report or replay. The following lab generates an incident offline. The recording command writes a new file.

```sh
./pulse lab --record lab.pulse
./pulse history lab.pulse
./pulse report lab.pulse
./pulse replay lab.pulse
./pulse classic --help
./pulse net --help
```

The dashboard’s `--json` output includes readings, alerts, interface rates and service suggestions. Suggestions can contain a process or container name and port. Directory listings and log text stay out of the export. A snapshot exits after collection. For a local health check with a status code, use `./pulse check --json`.

See the [PulseCLI investigation guide](pulsecli.md), [NetScope guide](netscope.md) and [engine notes](engineering.md).

## Build and verify

The binary uses the Go standard library. Use Go 1.27 or later for builds matching this release. macOS builds use the Apple command line tools with cgo for system counters and SQLite. Linux and Windows use portable recordings. Portable recordings can also be read on macOS. Per-application NetScope traffic via `nettop` is macOS-specific. Interface counters work on all three platforms.

Build a single native executable from source with `go build -trimpath -o pulse ./cmd/pulse` or `go build -trimpath -o pulse.exe ./cmd/pulse` on Windows. Go and the build tools are unnecessary when using a packaged binary.

On a Mac with Python 3 and Go available, the following commands run tests, check for races and create the complete release package under `dist/v1.2.0`.

```sh
make verify
make race
make release
```

The integration tests use private pseudo-terminals, temporary files and an isolated SSH substitute. They exercise the Mac collector directly, simulate Linux system files and simulate Windows SSH responses. A native Windows test covers PowerShell and the local console-independent collectors when run there. Use `go test ./...` on the target OS for native tests.

`make release` also generates `install.sh` with the version and hashes of the three standalone Unix binaries. It tests installation and updates offline in temporary home directories. Before tagging, review and copy the generated `install.sh` back to the repository root if it changed. Publish the files listed in the output directory’s `SHA256SUMS` along with that checksum file. The build itself uploads nothing.
