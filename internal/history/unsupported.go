//go:build !darwin || !cgo

package history

import "errors"

const useSQLite = false

func openSQLite(string, bool) (storage, error) {
	return nil, errors.New("SQLite recordings require the macOS build with cgo")
}
