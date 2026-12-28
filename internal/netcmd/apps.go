package netcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"pulsedash/internal/netprobe/source"
	"pulsedash/internal/netprobe/ui"
)

func apps(ctx context.Context, o options) error {
	items, elapsed, err := source.Apps(ctx, o.Interval, o.demo)
	if ctx.Err() != nil {
		return nil
	}
	if o.json {
		reply := map[string]any{"scope": "visible-processes", "simulated": o.demo, "processes": items}
		if err != nil {
			reply["error"] = err.Error()
		} else {
			reply["observed_seconds"] = elapsed.Seconds()
		}
		if encErr := json.NewEncoder(os.Stdout).Encode(reply); encErr != nil {
			return encErr
		}
		if err != nil {
			return errors.New("process data unavailable")
		}
		return nil
	}
	if err != nil {
		return err
	}
	label := "LOCAL MAC"
	if o.demo {
		label = "DEMO / SIMULATED"
	}
	fmt.Printf("NETSCOPE   %s   •   Visible processes across interfaces   •   %s\n", label, ui.Duration(elapsed))
	fmt.Printf("%-33s%14s%14s\n", "PROCESS.PID", "RECEIVED", "SENT")
	for _, a := range items {
		fmt.Printf("%-33.33s%14s%14s\n", a.Name, ui.Bytes(a.RX), ui.Bytes(a.TX))
	}
	fmt.Println("Top 10 by transferred bytes. Only processes visible in both readings.")
	return nil
}
