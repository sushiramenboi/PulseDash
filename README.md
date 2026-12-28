# PulseDash

PulseDash is a terminal dashboard for macOS, Linux, and Windows. Use it to watch your own computer or switch between remote machines over SSH. You don’t need to install an agent on each server.

See CPU, memory, disk, and network activity alongside Docker containers, processes, API checks, databases, and logs. If a container stops, you can check its exit code and recent logs on the same screen.

## Quick start

This repository currently contains the guide only. If you already have the PulseDash bundle, extract it and open a terminal in the `PulseDash` folder.

| Platform | Offline demo | Start monitoring |
| --- | --- | --- |
| macOS or Linux | `./pulse demo` | `./pulse` |
| Windows PowerShell | `.\pulse.cmd demo` | `.\pulse.cmd` |

1. Select **This computer** or an SSH host and press **Enter**.
2. To add a host, press **N** in the server list. Leave **Server OS** on **auto** and press **Ctrl-T** to test the connection.
3. Use **S** to switch hosts, **Tab** to move between panels, **?** for help, and **Q** to quit.

SSH monitoring requires an OpenSSH client. Remote macOS and Linux hosts need Python 3.8+. Windows hosts need Windows PowerShell 5.1 with CIM access.
