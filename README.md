# PulseDash

PulseDash is a terminal dashboard for macOS, Linux, and Windows. Use it to watch your own computer or switch between remote machines over SSH. You don’t need to install an agent on each server.

See CPU, memory, disk, and network activity alongside Docker containers, processes, API checks, databases, and logs. If a container stops, you can check its exit code and recent logs on the same screen.

![PulseDash offline demo showing a stopped n8n container and its exit code in the logs](docs/dashboard.svg)

## Quick start

This is a project preview. The source and installers aren’t published here yet. If you have the PulseDash ZIP, extract it and open a terminal in the `PulseDash` folder.

| Platform | Offline demo | Start monitoring |
| --- | --- | --- |
| macOS or Linux | `./pulse demo` | `./pulse` |
| Windows PowerShell | `.\pulse.cmd demo` | `.\pulse.cmd` |

1. Select **This computer** or an SSH host and press **Enter**.
2. To add a host, press **N** in the server list. Leave **Server OS** on **auto** and press **Ctrl-T** to test the connection.
3. Use **S** to switch hosts, **Tab** to move between panels, **?** for help, and **Q** to quit.

SSH monitoring requires an OpenSSH client. Remote macOS and Linux hosts need Python 3.8+. Windows hosts need Windows PowerShell 5.1 with CIM access.
