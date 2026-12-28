//go:build darwin && cgo

package history

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>

static int write_window(sqlite3_stmt *s, const char *mode, const char *name, const void *data, int n) {
    return sqlite3_bind_text(s,2,mode,-1,SQLITE_TRANSIENT)==SQLITE_OK &&
           sqlite3_bind_text(s,5,name,-1,SQLITE_TRANSIENT)==SQLITE_OK &&
           sqlite3_bind_blob(s,6,data,n,SQLITE_TRANSIENT)==SQLITE_OK &&
           sqlite3_step(s)==SQLITE_DONE;
}
*/
import "C"

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"
)

const useSQLite = true

type sqlite struct{ db *C.sqlite3 }

func openSQLite(path string, write bool) (storage, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errInvalid
	}
	// On macOS /var is itself a symlink. Resolve parent directories but
	// continue to reject a symlink at the recording's final path.
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, errInvalid
	}
	abs = filepath.Join(dir, filepath.Base(abs))
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a local recording file")
	}
	flags := C.int(C.SQLITE_OPEN_READONLY)
	if write {
		flags = C.SQLITE_OPEN_READWRITE
	}
	name := C.CString(abs)
	defer C.free(unsafe.Pointer(name))
	d := &sqlite{}
	if C.sqlite3_open_v2(name, &d.db, flags|C.SQLITE_OPEN_NOFOLLOW, nil) != C.SQLITE_OK {
		d.Close()
		return nil, errInvalid
	}
	C.sqlite3_busy_timeout(d.db, 1000)
	C.sqlite3_limit(d.db, C.SQLITE_LIMIT_LENGTH, maxPacked+4096)
	if !d.exec("PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY;") {
		d.Close()
		return nil, errInvalid
	}
	if write {
		if !d.exec("PRAGMA application_id=1347767379; PRAGMA user_version=1; CREATE TABLE windows(id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, mode TEXT, frames INTEGER, incidents INTEGER, latest TEXT, started INTEGER NOT NULL, payload BLOB NOT NULL);") {
			d.Close()
			return nil, errWrite
		}
	} else {
		s, err := d.prepare("SELECT application_id,user_version FROM pragma_application_id(),pragma_user_version()")
		if err != nil {
			d.Close()
			return nil, errInvalid
		}
		ok := C.sqlite3_step(s) == C.SQLITE_ROW && C.sqlite3_column_int(s, 0) == 1347767379 && C.sqlite3_column_int(s, 1) == 1
		C.sqlite3_finalize(s)
		if !ok {
			d.Close()
			return nil, errInvalid
		}
	}
	return d, nil
}

func (d *sqlite) Close() {
	if d.db != nil {
		C.sqlite3_close(d.db)
		d.db = nil
	}
}
func (d *sqlite) exec(q string) bool {
	sql := C.CString(q)
	defer C.free(unsafe.Pointer(sql))
	return C.sqlite3_exec(d.db, sql, nil, nil, nil) == C.SQLITE_OK
}
func (d *sqlite) prepare(q string) (*C.sqlite3_stmt, error) {
	sql := C.CString(q)
	defer C.free(unsafe.Pointer(sql))
	var s *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(d.db, sql, -1, &s, nil) != C.SQLITE_OK {
		return nil, errInvalid
	}
	return s, nil
}

func (d *sqlite) put(w Window, data []byte, cutoff time.Time) error {
	if !d.exec("BEGIN IMMEDIATE") {
		return errWrite
	}
	committed := false
	defer func() {
		if !committed {
			d.exec("ROLLBACK")
		}
	}()
	s, err := d.prepare("INSERT INTO windows(at,mode,frames,incidents,latest,payload,started) VALUES(?,?,?,?,?,?,?)")
	if err != nil {
		return errWrite
	}
	mode, name := C.CString(w.Mode), C.CString(w.Latest)
	defer C.free(unsafe.Pointer(mode))
	defer C.free(unsafe.Pointer(name))
	C.sqlite3_bind_int64(s, 1, C.sqlite3_int64(w.At.UnixNano()))
	C.sqlite3_bind_int(s, 3, C.int(w.Frames))
	C.sqlite3_bind_int(s, 4, C.int(w.Incidents))
	C.sqlite3_bind_int64(s, 7, C.sqlite3_int64(w.Start.UnixNano()))
	ok := C.write_window(s, mode, name, unsafe.Pointer(&data[0]), C.int(len(data))) != 0
	C.sqlite3_finalize(s)
	if !ok {
		return errWrite
	}
	// Bound total compressed data independently of the retention period.
	s, err = d.prepare("DELETE FROM windows WHERE started < ? OR id IN (SELECT id FROM (SELECT id, sum(length(payload)) OVER (ORDER BY id DESC) AS total FROM windows) WHERE total>67108864)")
	if err != nil {
		return errWrite
	}
	C.sqlite3_bind_int64(s, 1, C.sqlite3_int64(cutoff.UnixNano()))
	ok = C.sqlite3_step(s) == C.SQLITE_DONE
	C.sqlite3_finalize(s)
	if !ok || !d.exec("COMMIT") {
		return errWrite
	}
	committed = true
	return nil
}

func header(s *C.sqlite3_stmt) Window {
	text := func(i C.int) string {
		if C.sqlite3_column_bytes(s, i) > 512 {
			return "\n"
		}
		return C.GoString((*C.char)(unsafe.Pointer(C.sqlite3_column_text(s, i))))
	}
	return Window{Start: time.Unix(0, int64(C.sqlite3_column_int64(s, 6))), ID: int64(C.sqlite3_column_int64(s, 0)), At: time.Unix(0, int64(C.sqlite3_column_int64(s, 1))), Mode: text(2), Frames: int(C.sqlite3_column_int(s, 3)), Incidents: int(C.sqlite3_column_int(s, 4)), Latest: text(5)}
}
func (d *sqlite) list() ([]Window, error) {
	s, err := d.prepare("SELECT id,at,mode,frames,incidents,latest,started FROM windows ORDER BY id DESC LIMIT 22000")
	if err != nil {
		return nil, err
	}
	defer C.sqlite3_finalize(s)
	var out []Window
	for {
		switch C.sqlite3_step(s) {
		case C.SQLITE_DONE:
			return out, nil
		case C.SQLITE_ROW:
			w := header(s)
			if !valid(w) {
				return nil, errInvalid
			}
			out = append(out, w)
		default:
			return nil, errInvalid
		}
	}
}
func (d *sqlite) load(id int64) (Window, []byte, error) {
	query := "SELECT id,at,mode,frames,incidents,latest,started,payload FROM windows"
	if id == 0 {
		query += " ORDER BY id DESC LIMIT 1"
	} else {
		query += " WHERE id=?"
	}
	s, err := d.prepare(query)
	if err != nil {
		return Window{}, nil, err
	}
	defer C.sqlite3_finalize(s)
	if id != 0 {
		C.sqlite3_bind_int64(s, 1, C.sqlite3_int64(id))
	}
	if C.sqlite3_step(s) != C.SQLITE_ROW {
		return Window{}, nil, errors.New("no matching recorded window")
	}
	w := header(s)
	size := C.sqlite3_column_bytes(s, 7)
	if !valid(w) || size <= 0 || size > maxPacked {
		return Window{}, nil, errInvalid
	}
	return w, C.GoBytes(C.sqlite3_column_blob(s, 7), size), nil
}
