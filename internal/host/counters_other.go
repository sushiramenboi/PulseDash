//go:build !windows && !linux && (!darwin || !cgo)

package host

// Unsupported builds still support HTTP, replay and demo without fabricating host data.
func counters() raw { return raw{} }
