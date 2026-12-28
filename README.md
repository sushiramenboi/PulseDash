# PulseDash

Monitor macOS, Linux, and Windows from one terminal. Run PulseDash on your computer or connect to other machines over SSH. You don’t need to install PulseDash on the remote machines.

See CPU, memory, disk, and network activity alongside Docker containers, processes, API checks, databases, and logs. In the demo below, the Docker panel shows that n8n stopped. The log shows its exit code.

![PulseDash demo showing a stopped n8n container and its exit code in the logs](docs/dashboard.svg)

## Quick start

From a source checkout, [build with Go](docs/guide.md#build-and-verify). If you have the prebuilt ZIP, extract it and open a terminal in the `PulseDash` folder.

| Platform | Try the offline demo | Start monitoring |
| --- | --- | --- |
| macOS or Linux | `./pulse demo` | `./pulse` |
| Windows PowerShell (ZIP) | `.\pulse.cmd demo` | `.\pulse.cmd` |
| Windows PowerShell (source build) | `.\pulse.exe demo` | `.\pulse.exe` |

Choose **This computer** or an SSH host and press **Enter**. Press **N** in the server list to add a host and **Ctrl-T** to test it. In the dashboard, use **S** to switch hosts, **?** for help, and **Q** to quit.

SSH monitoring requires OpenSSH on your computer and Python 3.8+ on macOS or Linux targets, or Windows PowerShell 5.1 with CIM access on Windows targets.

[User guide](docs/guide.md) · [SSH setup](docs/guide.md#connect-over-ssh) · [Build from source](docs/guide.md#build-and-verify) · [Example fleet](examples/mixed.example.json)
