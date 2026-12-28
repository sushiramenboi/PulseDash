// PulseDash keeps the original clients available as explicit subcommands.
package main

import (
	"os"
	"pulsedash/internal/classic"
	"pulsedash/internal/dashboard"
	"pulsedash/internal/netcmd"
)

func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "net", "netscope":
			return netcmd.Run(args[1:])
		case "classic", "pulsecli":
			return classic.Run(args[1:])
		case "lab", "history", "report", "replay", "watch", "incidents", "rewind", "map", "doctor", "config", "check":
			return classic.Run(args)
		}
	}
	return dashboard.Run(args)
}
func main() { os.Exit(run(os.Args[1:])) }
