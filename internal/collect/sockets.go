package collect

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"syscall"
	"time"
)

type endpoint struct{ kind, path string }

func dockerReason(e error) string {
	if runtime.GOOS == "windows" {
		if errors.Is(e, os.ErrPermission) {
			return "Docker access denied · check pipe permissions"
		}
		if errors.Is(e, os.ErrNotExist) {
			return "Docker pipe missing · check engine or user"
		}
	}
	switch {
	case errors.Is(e, os.ErrPermission):
		return "Docker access denied · check socket permissions"
	case errors.Is(e, os.ErrNotExist):
		return "Docker socket missing · check engine or user"
	case errors.Is(e, syscall.ECONNREFUSED):
		return "Docker daemon is not running"
	case errors.Is(e, context.DeadlineExceeded):
		return "Docker request timed out"
	}
	return "Docker API unavailable · check daemon and permissions"
}

// Select a populated engine rather than hiding a user's containers behind
// an empty system daemon. Preserve the chosen socket for the entire session.
func chooseDocker(parent context.Context, opts []endpoint, names []string) *dockerAPI {
	return selectEngine(parent, opts, names, dockerAt)
}
func selectEngine(parent context.Context, opts []endpoint, names []string, open func(endpoint) *dockerAPI) *dockerAPI {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var empty, failed *dockerAPI
	var lastErr error
	for _, opt := range opts {
		d := open(opt)
		var rows []listed
		err := d.fetch(ctx, "/containers/json?all=1", &rows)
		if err != nil {
			d.client.CloseIdleConnections()
			if failed == nil || errors.Is(lastErr, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				failed = d
				lastErr = err
			}
			continue
		}
		matches := false
		for _, r := range rows {
			if len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { return slices.Contains(r.Names, "/"+n) }) {
				matches = true
				break
			}
		}
		if matches {
			if empty != nil {
				empty.client.CloseIdleConnections()
			}
			return d
		}
		if empty == nil {
			empty = d
		} else {
			d.client.CloseIdleConnections()
		}
	}
	if empty != nil {
		return empty
	}
	if failed != nil {
		return failed
	}
	return newDocker()
}
