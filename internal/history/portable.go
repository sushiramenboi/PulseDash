package history

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Portable recordings reuse the same private, compressed windows as SQLite.
// The small index lets reports enumerate windows without decompressing them.
// Each checkpoint replaces the bounded file using a sibling temporary file.
const magic = "PULSECLI/1\n"
const maxArchive = 64 << 20
const maxEntries = 22000

type entry struct {
	Window
	Offset int64
	Size   int
	CRC    uint32
}

type portable struct {
	path      string
	original  os.FileInfo
	reader    *os.File
	entries   []entry // oldest first
	dataStart int64
}

func open(path string, write bool) (storage, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errInvalid
	}
	if write {
		if useSQLite {
			return openSQLite(path, true)
		}
		return &portable{path: path, original: info}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errInvalid
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		f.Close()
		return nil, errInvalid
	}
	var prefix [len(magic) + 4]byte
	if _, err = io.ReadFull(f, prefix[:]); err != nil {
		f.Close()
		return nil, errInvalid
	}
	if string(prefix[:len(magic)]) != magic {
		f.Close()
		if string(prefix[:len(magic)]) == "SQLite form" {
			return openSQLite(path, false)
		}
		return nil, errInvalid
	}
	n := binary.LittleEndian.Uint32(prefix[len(magic):])
	if n == 0 || n > 16<<20 {
		f.Close()
		return nil, errInvalid
	}
	index := make([]byte, n)
	p := &portable{path: path, reader: f, dataStart: int64(len(prefix)) + int64(n)}
	_, err = io.ReadFull(f, index)
	if err != nil || json.Unmarshal(index, &p.entries) != nil || len(p.entries) == 0 || len(p.entries) > maxEntries {
		f.Close()
		return nil, errInvalid
	}
	var end, id int64
	for _, e := range p.entries {
		if !valid(e.Window) || e.ID <= id || e.Offset != end || e.Size <= 0 || e.Size > maxPacked {
			f.Close()
			return nil, errInvalid
		}
		end += int64(e.Size)
		id = e.ID
	}
	if end > maxArchive || end+p.dataStart != st.Size() {
		f.Close()
		return nil, errInvalid
	}
	return p, nil
}

func (p *portable) Close() {
	if p.reader != nil {
		p.reader.Close()
	}
}

func (p *portable) list() ([]Window, error) {
	out := make([]Window, len(p.entries))
	for i, v := range p.entries {
		out[len(out)-1-i] = v.Window
	}
	return out, nil
}

func (p *portable) load(id int64) (Window, []byte, error) {
	if len(p.entries) == 0 {
		return Window{}, nil, errInvalid
	}
	if id == 0 {
		id = p.entries[len(p.entries)-1].ID
	}
	i, found := slices.BinarySearchFunc(p.entries, id, func(e entry, v int64) int {
		if e.ID < v {
			return -1
		}
		if e.ID > v {
			return 1
		}
		return 0
	})
	if !found {
		return Window{}, nil, errInvalid
	}
	e := p.entries[i]
	buf := make([]byte, e.Size)
	if _, err := p.reader.ReadAt(buf, p.dataStart+e.Offset); err != nil || crc32.ChecksumIEEE(buf) != e.CRC {
		return Window{}, nil, errInvalid
	}
	return e.Window, buf, nil
}

func (p *portable) put(w Window, data []byte, cutoff time.Time) error {
	last := len(p.entries)
	w.ID = 1
	if last > 0 {
		w.ID = p.entries[last-1].ID + 1
	}
	first := last
	size := len(data)
	for first > 0 && last-first+1 < maxEntries {
		prev := p.entries[first-1]
		if prev.Start.Before(cutoff) || size+prev.Size > maxArchive {
			break
		}
		size += prev.Size
		first--
	}
	entries := slices.Clone(p.entries[first:])
	var offset int64
	for i := range entries {
		entries[i].Offset = offset
		offset += int64(entries[i].Size)
	}
	entries = append(entries, entry{w, offset, len(data), crc32.ChecksumIEEE(data)})
	index, err := json.Marshal(entries)
	if err != nil || len(index) > 16<<20 {
		return errLarge
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.path), ".pulsecli-*.tmp")
	if err != nil {
		return errWrite
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	if _, err = io.WriteString(tmp, magic); err != nil {
		return errWrite
	}
	if err = binary.Write(tmp, binary.LittleEndian, uint32(len(index))); err != nil {
		return errWrite
	}
	if _, err = tmp.Write(index); err != nil {
		return errWrite
	}
	if offset > 0 {
		old, err := os.Open(p.path)
		if err != nil {
			return errWrite
		}
		n, err := io.Copy(tmp, io.NewSectionReader(old, p.dataStart+p.entries[first].Offset, offset))
		old.Close()
		if err != nil || n != offset {
			return errWrite
		}
	}
	if _, err = tmp.Write(data); err != nil {
		return errWrite
	}
	info, err := tmp.Stat()
	if err != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return errWrite
	}
	current, err := os.Lstat(p.path)
	if err != nil || !os.SameFile(p.original, current) || os.Rename(tmp.Name(), p.path) != nil {
		return errWrite
	}
	p.original = info
	p.entries = entries
	p.dataStart = int64(len(magic) + 4 + len(index))
	return nil
}
