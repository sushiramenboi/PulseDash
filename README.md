# PulseDash

Monitor CPU, memory, disk, network traffic, processes and logs from one terminal. Run PulseDash locally or connect over SSH. If Docker is running and accessible, PulseDash also shows your containers.

## Install or update on Linux and macOS

Paste this line into **Bash or Zsh** on Linux (x64 or ARM64) or macOS 13+ (Intel or Apple silicon).

```sh
curl -fsSL --retry 3 https://github.com/sushiramenboi/PulseDash/releases/latest/download/install.sh | sh && export PATH="$HOME/.local/bin:$PATH"
```

The [installer](install.sh) verifies the download and adds `~/.local/bin` to your shell’s PATH if needed. No sudo, Go or Docker required.

## Run from any folder

```sh
pulse          # Choose this computer or an SSH host
pulse local    # Monitor this computer immediately
pulse demo     # Try the offline demo
```

Press **Enter** to select a host, **S** to switch, **?** for help and **Q** to quit. In the demo, the Docker panel shows that n8n stopped and the log shows its exit code.

![PulseDash demo showing a stopped n8n container and its exit code in the logs](docs/dashboard.svg)

**Windows and offline use** — Download the all-platforms ZIP from [Releases](https://github.com/sushiramenboi/PulseDash/releases/latest). Extract it and run `.\pulse.cmd` in PowerShell or `./pulse` on Linux and macOS from the extracted `PulseDash` folder.

**Remote monitoring** — Press **N** in the server list to add a host and **Ctrl-T** to test it. You need OpenSSH on your computer and Python 3.8+ on macOS or Linux targets, or Windows PowerShell 5.1 with CIM access on Windows targets.

[User guide](docs/guide.md) · [SSH setup](docs/guide.md#connect-over-ssh) · [Build from source](docs/guide.md#build-and-verify) · [Example fleet](examples/mixed.example.json)
