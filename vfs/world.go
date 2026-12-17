// Package vfs provides vfs.
package vfs

import (
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"strings"
	"time"
)

var (
	// ErrInvalidPath indicates invalid.
	ErrInvalidPath = errors.New("invalid path")
	// ErrNotFound indicates not found.
	ErrNotFound = fs.ErrNotExist
	// ErrNotDir indicates not dir.
	ErrNotDir = errors.New("not a directory")
	// ErrIsDir indicates is dir.
	ErrIsDir = errors.New("is a directory")
)

// World represents a mutable view of a content-addressed filesystem state.
type World struct {
	store Store
	root  Hash
}

// NewWorld creates a new world starting from an empty tree.
func NewWorld(s Store) *World {
	empty := Tree{}
	b := empty.Encode()
	h, _ := s.Put(b)
	return &World{store: s, root: h}
}

// Fork creates a new World from an existing snapshot in O(1).
func Fork(s Store, snap Snapshot) *World {
	return &World{store: s, root: snap.Root}
}

// Snapshot returns the current world state hash in O(1).
func (w *World) Snapshot() Snapshot {
	return Snapshot{Root: w.root}
}

// Store returns the content-addressed store backing this world.
func (w *World) Store() Store {
	return w.store
}

// ApplyBatch inserts or overwrites a batch of files into the world in a single
// bottom-up Merkle tree pass without retaining intermediate tree objects (SRS NFR-2.1).
func (w *World) ApplyBatch(files []FileSpec) error {
	if len(files) == 0 {
		return nil
	}
	if w.root == EmptyTreeHash {
		snap, err := BuildSnapshot(w.store, files)
		if err != nil {
			return err
		}
		w.root = snap.Root
		return nil
	}
	root, err := hydrateBatchNode(w.store, w.root)
	if err != nil {
		return err
	}
	if err := applyBatchToNode(root, files); err != nil {
		return err
	}
	h, err := flushBatchNode(w.store, root)
	if err != nil {
		return err
	}
	w.root = h
	return nil
}

// isValidPath checks for strict path rules: no absolute paths, no ., no .., no empty components.
func isValidPath(p string) bool {
	if p == "" || p[0] == '/' || p[len(p)-1] == '/' || !fs.ValidPath(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' || p[i] == '\x00' {
			return false
		}
	}
	for start := 0; start < len(p); {
		end := strings.IndexByte(p[start:], '/')
		var part string
		if end < 0 {
			part = p[start:]
			start = len(p)
		} else {
			part = p[start : start+end]
			start += end + 1
		}
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (w *World) loadTree(h Hash) (Tree, error) {
	return loadTree(w.store, h)
}

func (w *World) saveTree(t Tree) (Hash, error) {
	if len(t) == 0 {
		return EmptyTreeHash, nil
	}
	t.Sort()
	b := t.Encode()
	return w.store.Put(b)
}

// WriteFile writes a file to the world, creating intermediate directories if needed.
func (w *World) WriteFile(p string, data []byte, mode uint32) error {
	if !isValidPath(p) {
		return ErrInvalidPath
	}

	blobHash, err := w.store.Put(data)
	if err != nil {
		return err
	}

	return w.putFileEntry(p, blobHash, mode, int64(len(data)))
}

// WriteFileChunked writes a file to the world using content-defined chunking (FR-1.12)
// when len(data) >= cfg.Threshold, falling back to WriteFile for smaller files.
func (w *World) WriteFileChunked(p string, data []byte, mode uint32, cfg CDCConfig) error {
	if !isValidPath(p) {
		return ErrInvalidPath
	}
	cfg = normalizeCDCConfig(cfg)
	if len(data) < cfg.Threshold {
		return w.WriteFile(p, data, mode)
	}

	manifestHash, _, err := StoreChunked(w.store, data, cfg)
	if err != nil {
		return err
	}
	return w.putFileEntry(p, manifestHash, mode, int64(len(data)))
}

func (w *World) putFileEntry(p string, blobHash Hash, mode uint32, size int64) error {
	slash := strings.LastIndexByte(p, '/')
	name := p
	dirPath := ""
	if slash >= 0 {
		dirPath = p[:slash]
		name = p[slash+1:]
	}
	entry := Entry{
		Name: name,
		Kind: KindFile,
		Hash: blobHash,
		Mode: mode,
		Size: size,
	}

	newRoot, err := w.putEntry(w.root, dirPath, entry)
	if err != nil {
		return err
	}
	w.root = newRoot
	return nil
}

type readOnlyGetter interface {
	getReadOnly(h Hash) ([]byte, bool)
}

type ownedPutter interface {
	putOwned(b []byte) Hash
}

func getStoreBytes(s Store, h Hash) ([]byte, bool) {
	if ro, ok := s.(readOnlyGetter); ok {
		return ro.getReadOnly(h)
	}
	return s.Get(h)
}

func putOwnedBytes(s Store, b []byte) (Hash, error) {
	if op, ok := s.(ownedPutter); ok {
		return op.putOwned(b), nil
	}
	return s.Put(b)
}

// findEncodedEntry locates targetName in a canonically encoded tree without allocating.
// Returns the byte offset of the entry's kind field, or -1 if not found or malformed.
func findEncodedEntry(b []byte, targetName string) int {
	if len(b) < 4 {
		return -1
	}
	count := binary.BigEndian.Uint32(b[0:4])
	offset := 4
	for i := uint32(0); i < count; i++ {
		if offset+2 > len(b) {
			return -1
		}
		nameLen := int(binary.BigEndian.Uint16(b[offset : offset+2]))
		offset += 2
		if offset+nameLen+45 > len(b) {
			return -1
		}
		nameBytes := b[offset : offset+nameLen]
		valOffset := offset + nameLen
		offset = valOffset + 45
		if len(nameBytes) == len(targetName) && string(nameBytes) == targetName {
			return valOffset
		}
	}
	return -1
}

func patchEncodedEntry(raw []byte, valOffset int, entry Entry) []byte {
	updated := make([]byte, len(raw))
	copy(updated, raw)
	updated[valOffset] = byte(entry.Kind)
	binary.BigEndian.PutUint32(updated[valOffset+1:valOffset+5], entry.Mode)
	binary.BigEndian.PutUint64(updated[valOffset+5:valOffset+13], uint64(entry.Size)) //nolint:gosec // non-negative file size
	copy(updated[valOffset+13:valOffset+45], entry.Hash[:])
	return updated
}

func (w *World) putEntry(dirHash Hash, dirPath string, entry Entry) (Hash, error) {
	var nextDir, restDir string
	if dirPath != "" {
		if slash := strings.IndexByte(dirPath, '/'); slash >= 0 {
			nextDir = dirPath[:slash]
			restDir = dirPath[slash+1:]
		} else {
			nextDir = dirPath
		}
	}

	// Zero-decode fast path when updating an existing entry along the path (NFR-1.3).
	if dirHash != EmptyTreeHash {
		if raw, ok := getStoreBytes(w.store, dirHash); ok {
			if nextDir == "" {
				if valOff := findEncodedEntry(raw, entry.Name); valOff >= 0 {
					return putOwnedBytes(w.store, patchEncodedEntry(raw, valOff, entry))
				}
			} else if valOff := findEncodedEntry(raw, nextDir); valOff >= 0 {
				if Kind(raw[valOff]) != KindDir {
					return dirHash, ErrNotDir
				}
				var childHash Hash
				copy(childHash[:], raw[valOff+13:valOff+45])
				newNextHash, err := w.putEntry(childHash, restDir, entry)
				if err != nil {
					return dirHash, err
				}
				if newNextHash == childHash {
					return dirHash, nil
				}
				dirEntry := Entry{
					Name: nextDir,
					Kind: KindDir,
					Hash: newNextHash,
					Mode: 0o755,
					Size: 0,
				}
				return putOwnedBytes(w.store, patchEncodedEntry(raw, valOff, dirEntry))
			}
		}
	}

	t, err := w.loadTree(dirHash)
	if err != nil {
		return dirHash, err
	}

	if nextDir == "" {
		// Replace or add entry
		idx := -1
		for i, e := range t {
			if e.Name == entry.Name {
				idx = i
				break
			}
		}
		if idx >= 0 {
			t[idx] = entry
		} else {
			t = append(t, entry)
		}
		return w.saveTree(t)
	}

	nextHash := EmptyTreeHash
	idx := -1
	for i, e := range t {
		if e.Name == nextDir {
			if e.Kind != KindDir {
				return dirHash, ErrNotDir
			}
			nextHash = e.Hash
			idx = i
			break
		}
	}

	newNextHash, err := w.putEntry(nextHash, restDir, entry)
	if err != nil {
		return dirHash, err
	}

	dirEntry := Entry{
		Name: nextDir,
		Kind: KindDir,
		Hash: newNextHash,
		Mode: 0o755,
		Size: 0,
	}

	if idx >= 0 {
		t[idx] = dirEntry
	} else {
		t = append(t, dirEntry)
	}
	return w.saveTree(t)
}

// ReadFile reads the content of a file from the world, transparently reassembling
// content-defined chunks when the file is stored as a CDC manifest (FR-1.12).
func (w *World) ReadFile(p string) ([]byte, error) {
	if !isValidPath(p) {
		return nil, ErrInvalidPath
	}

	entry, err := w.getEntry(p)
	if err != nil {
		return nil, err
	}
	if entry.Kind != KindFile {
		return nil, ErrIsDir
	}

	return ReadChunked(w.store, entry.Hash)
}

func (w *World) getEntry(p string) (Entry, error) {
	if p == "." {
		return Entry{Name: ".", Kind: KindDir, Hash: w.root, Mode: 0o755}, nil
	}
	parts := strings.Split(p, "/")
	curr := w.root
	var lastEntry Entry

	for i, part := range parts {
		t, err := w.loadTree(curr)
		if err != nil {
			return Entry{}, err
		}
		found := false
		for _, e := range t {
			if e.Name == part {
				lastEntry = e
				curr = e.Hash
				found = true
				break
			}
		}
		if !found {
			return Entry{}, ErrNotFound
		}
		if i < len(parts)-1 && lastEntry.Kind != KindDir {
			return Entry{}, ErrNotDir
		}
	}
	return lastEntry, nil
}

// Remove removes a file or directory from the world.
func (w *World) Remove(p string) error {
	if !isValidPath(p) {
		return ErrInvalidPath
	}
	parts := strings.Split(p, "/")
	newRoot, err := w.removeEntry(w.root, parts)
	if err != nil {
		return err
	}
	w.root = newRoot
	return nil
}

func (w *World) removeEntry(dirHash Hash, parts []string) (Hash, error) {
	t, err := w.loadTree(dirHash)
	if err != nil {
		return dirHash, err
	}

	target := parts[0]
	idx := -1
	for i, e := range t {
		if e.Name == target {
			idx = i
			break
		}
	}
	if idx < 0 {
		return dirHash, ErrNotFound
	}

	if len(parts) == 1 {
		// Remove it
		t = append(t[:idx], t[idx+1:]...)
		return w.saveTree(t)
	}

	if t[idx].Kind != KindDir {
		return dirHash, ErrNotDir
	}

	newHash, err := w.removeEntry(t[idx].Hash, parts[1:])
	if err != nil {
		return dirHash, err
	}

	t[idx].Hash = newHash
	return w.saveTree(t)
}

// fs.FS implementation

// Open opens file.
func (w *World) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	entry, err := w.getEntry(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if entry.Kind == KindDir {
		return &dirFile{w: w, entry: entry, path: name}, nil
	}
	b, err := ReadChunked(w.store, entry.Hash)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &regFile{entry: entry, data: b, path: name}, nil
}

// ReadDir reads dir.
func (w *World) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	entry, err := w.getEntry(name)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	if entry.Kind != KindDir {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: ErrNotDir}
	}
	t, err := w.loadTree(entry.Hash)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}

	res := make([]fs.DirEntry, 0, len(t))
	for _, e := range t {
		res = append(res, &dirEntry{entry: e})
	}
	return res, nil
}

// Stat stats file.
func (w *World) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	entry, err := w.getEntry(name)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return &fileInfo{entry: entry}, nil
}

// File structures for fs.FS

type regFile struct {
	entry Entry
	data  []byte
	path  string
	off   int64
}

func (f *regFile) Stat() (fs.FileInfo, error) { return &fileInfo{entry: f.entry}, nil }
func (f *regFile) Read(b []byte) (int, error) {
	if f.off >= int64(len(f.data)) { //nolint:gosec // offset and slice length are bounded in-memory byte counts
		return 0, io.EOF
	}
	n := copy(b, f.data[f.off:])
	f.off += int64(n) //nolint:gosec // n is bounded by len(b)
	return n, nil
}
func (f *regFile) Close() error { return nil }

type dirFile struct {
	w     *World
	entry Entry
	path  string
	off   int
}

func (d *dirFile) Stat() (fs.FileInfo, error) { return &fileInfo{entry: d.entry}, nil }
func (d *dirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.path, Err: ErrIsDir}
}
func (d *dirFile) Close() error { return nil }
func (d *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	t, err := d.w.loadTree(d.entry.Hash)
	if err != nil {
		return nil, err
	}
	if d.off >= len(t) {
		if n <= 0 {
			return nil, nil
		}
		return nil, io.EOF
	}

	end := len(t)
	if n > 0 && d.off+n < end {
		end = d.off + n
	}
	res := make([]fs.DirEntry, 0, end-d.off)
	for _, e := range t[d.off:end] {
		res = append(res, &dirEntry{entry: e})
	}
	d.off = end
	return res, nil
}

type fileInfo struct {
	entry Entry
}

func (fi *fileInfo) Name() string { return fi.entry.Name }
func (fi *fileInfo) Size() int64  { return fi.entry.Size }
func (fi *fileInfo) Mode() fs.FileMode {
	m := fs.FileMode(fi.entry.Mode)
	if fi.entry.Kind == KindDir {
		m |= fs.ModeDir
	}
	return m
}
func (fi *fileInfo) ModTime() time.Time { return time.Time{} } // No timestamps
func (fi *fileInfo) IsDir() bool        { return fi.entry.Kind == KindDir }
func (fi *fileInfo) Sys() any           { return nil }

type dirEntry struct {
	entry Entry
}

func (de *dirEntry) Name() string { return de.entry.Name }
func (de *dirEntry) IsDir() bool  { return de.entry.Kind == KindDir }
func (de *dirEntry) Type() fs.FileMode {
	if de.entry.Kind == KindDir {
		return fs.ModeDir
	}
	return 0
}
func (de *dirEntry) Info() (fs.FileInfo, error) { return &fileInfo{entry: de.entry}, nil }
