// Package vfs provides vfs.
package vfs

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mindfiredigital/zygote/internal/compress"
	"lukechampine.com/blake3"
)

type memObject struct {
	data    []byte
	modTime time.Time
}

// MemStore is an in-memory implementation of Store.
type MemStore struct {
	mu      sync.RWMutex
	objects map[Hash]memObject
}

// NewMemStore creates a new MemStore.
func NewMemStore() *MemStore {
	return &MemStore{
		objects: make(map[Hash]memObject),
	}
}

type blake3State struct {
	h   *blake3.Hasher
	sum [32]byte
}

var blake3Pool = sync.Pool{
	New: func() any {
		return &blake3State{h: blake3.New(32, nil)}
	},
}

// sumBLAKE3 computes the BLAKE3-256 digest of b while avoiding goroutine-spawning
// and eigentree heap allocations for small-to-medium payloads (such as Merkle tree nodes).
func sumBLAKE3(b []byte) Hash {
	const (
		blake3ChunkSize       = 1024
		parallelHashThreshold = 64 * 1024
	)
	if len(b) <= blake3ChunkSize {
		return Hash(blake3.Sum256(b))
	}
	st := blake3Pool.Get().(*blake3State)
	st.h.Reset()
	if len(b) <= parallelHashThreshold {
		for off := 0; off < len(b); off += blake3ChunkSize {
			end := off + blake3ChunkSize
			if end > len(b) {
				end = len(b)
			}
			_, _ = st.h.Write(b[off:end])
		}
	} else {
		_, _ = st.h.Write(b)
	}
	st.h.Sum(st.sum[:0])
	out := Hash(st.sum)
	blake3Pool.Put(st)
	return out
}

// Put stores a blob and returns its BLAKE3 hash.
func (s *MemStore) Put(b []byte) (Hash, error) {
	hash := sumBLAKE3(b)

	s.mu.Lock()
	defer s.mu.Unlock()

	if obj, exists := s.objects[hash]; exists {
		obj.modTime = time.Now()
		s.objects[hash] = obj
		return hash, nil
	}

	clone := make([]byte, len(b))
	copy(clone, b)
	s.objects[hash] = memObject{
		data:    clone,
		modTime: time.Now(),
	}
	return hash, nil
}

// Get retrieves a blob by its hash.
func (s *MemStore) Get(h Hash) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	obj, ok := s.objects[h]
	if !ok {
		return nil, false
	}

	clone := make([]byte, len(obj.data))
	copy(clone, obj.data)
	return clone, true
}

// getReadOnly returns the immutable stored slice without copying for internal VFS readers.
func (s *MemStore) getReadOnly(h Hash) ([]byte, bool) {
	s.mu.RLock()
	obj, ok := s.objects[h]
	s.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return obj.data, true
}

// putOwned stores an already-owned immutable byte slice without an extra defensive copy.
func (s *MemStore) putOwned(b []byte) Hash {
	hash := sumBLAKE3(b)

	s.mu.Lock()
	if obj, exists := s.objects[hash]; exists {
		obj.modTime = time.Now()
		s.objects[hash] = obj
		s.mu.Unlock()
		return hash
	}
	s.objects[hash] = memObject{
		data:    b,
		modTime: time.Now(),
	}
	s.mu.Unlock()
	return hash
}

// Delete removes an object by its hash.
func (s *MemStore) Delete(h Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.objects, h)
	return nil
}

func (s *MemStore) deleteIfOlderThan(h Hash, cutoff time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	obj, ok := s.objects[h]
	if !ok {
		return false, nil
	}
	if !cutoff.IsZero() && !obj.modTime.Before(cutoff) {
		return false, nil
	}
	delete(s.objects, h)
	return true, nil
}

// Objects returns all object hashes stored in the MemStore.
func (s *MemStore) Objects() ([]Hash, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	hashes := make([]Hash, 0, len(s.objects))
	for h := range s.objects {
		hashes = append(hashes, h)
	}
	return hashes, nil
}

// Stat retrieves metadata about an object in MemStore.
func (s *MemStore) Stat(h Hash) (ObjectInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	obj, ok := s.objects[h]
	if !ok {
		return ObjectInfo{}, os.ErrNotExist
	}

	return ObjectInfo{
		Hash:    h,
		Size:    int64(len(obj.data)),
		ModTime: obj.modTime,
	}, nil
}

// DiskStore is an on-disk implementation of Store.
type DiskStore struct {
	mu       sync.RWMutex
	root     string
	compress bool
}

// NewDiskStore creates a new DiskStore, creating the root directory if necessary.
func NewDiskStore(root string) (*DiskStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil { //nolint:gosec // store root directory needs standard traversal permissions
		return nil, err
	}
	return &DiskStore{root: root}, nil
}

// NewCompressedDiskStore creates a new DiskStore with Zstandard compression enabled (FR-4.10).
func NewCompressedDiskStore(root string) (*DiskStore, error) {
	s, err := NewDiskStore(root)
	if err != nil {
		return nil, err
	}
	s.compress = true
	return s, nil
}

// SetCompression enables or disables transparent Zstandard compression for newly written objects.
func (s *DiskStore) SetCompression(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.compress = enabled
}

// IsCompressed reports whether compression is enabled on the DiskStore.
func (s *DiskStore) IsCompressed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.compress
}

// Root returns the root directory path of the DiskStore.
func (s *DiskStore) Root() string {
	return s.root
}

// Put stores a blob to disk using a hash-prefixed fan-out.
func (s *DiskStore) Put(b []byte) (Hash, error) {
	hash := sumBLAKE3(b)
	hexHash := hex.EncodeToString(hash[:])

	dir := filepath.Join(s.root, hexHash[:2])
	path := filepath.Join(dir, hexHash[2:])

	s.mu.RLock()
	compressEnabled := s.compress
	// Check if exists and refresh mtime while holding RLock so GC/Delete cannot race.
	if _, err := os.Stat(path); err == nil {
		now := time.Now()
		if chtErr := os.Chtimes(path, now, now); chtErr == nil {
			s.mu.RUnlock()
			return hash, nil
		}
	}
	s.mu.RUnlock()

	// Compress outside the exclusive lock to minimize contention.
	payload := b
	if compressEnabled {
		compressed := compress.Compress(b)
		if len(compressed) < len(b) {
			payload = compressed
		}
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return hash, err
	}
	tmpPath := path + ".tmp" + hex.EncodeToString(rnd[:])

	// Hold RLock across the atomic temp-file write + fsync + rename so concurrent
	// Put/Get/Stat/Objects calls proceed in parallel while Delete/GC (which take
	// exclusive Lock) remain strictly mutually excluded.
	s.mu.RLock()
	defer s.mu.RUnlock()

	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // CAS fan-out directory needs standard permissions
		return hash, err
	}

	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o444) //nolint:gosec // immutable content-addressed object file
	if err != nil {
		return hash, err
	}
	if _, err := f.Write(payload); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath) //nolint:errcheck,gosec // best-effort cleanup of failed temp write
		return hash, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath) //nolint:errcheck,gosec // best-effort cleanup of failed temp write
		return hash, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath) //nolint:errcheck,gosec // best-effort cleanup of failed temp write
		return hash, err
	}

	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath) //nolint:errcheck,gosec // best-effort cleanup of failed temp write
		return hash, err
	}

	return hash, nil
}

// Get retrieves a blob from disk by its hash, automatically decompressing if zstd-compressed.
func (s *DiskStore) Get(h Hash) ([]byte, bool) {
	b, err := s.getChecked(h)
	if err != nil {
		return nil, false
	}
	return b, true
}

func (s *DiskStore) getChecked(h Hash) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	hexHash := hex.EncodeToString(h[:])
	path := filepath.Join(s.root, hexHash[:2], hexHash[2:])

	b, err := os.ReadFile(path) //nolint:gosec // path is derived strictly from hex-encoded BLAKE3 hash
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrMissingBlock
		}
		return nil, err
	}

	if compress.IsCompressed(b) {
		if decompressed, err := compress.Decompress(b); err == nil {
			if Hash(blake3.Sum256(decompressed)) == h {
				return decompressed, nil
			}
		}
	}

	if Hash(blake3.Sum256(b)) == h {
		return b, nil
	}

	return nil, ErrCorruptBlock
}

// Delete removes an object file from disk by its hash.
func (s *DiskStore) Delete(h Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.deleteLocked(h)
}

func (s *DiskStore) deleteLocked(h Hash) error {
	hexHash := hex.EncodeToString(h[:])
	dir := filepath.Join(s.root, hexHash[:2])
	path := filepath.Join(dir, hexHash[2:])

	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// Attempt to remove empty fan-out directory (ignored if non-empty)
	_ = os.Remove(dir)
	return nil
}

func (s *DiskStore) deleteIfOlderThan(h Hash, cutoff time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !cutoff.IsZero() {
		hexHash := hex.EncodeToString(h[:])
		path := filepath.Join(s.root, hexHash[:2], hexHash[2:])
		fi, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		if !fi.ModTime().Before(cutoff) {
			return false, nil
		}
	}
	if err := s.deleteLocked(h); err != nil {
		return false, err
	}
	return true, nil
}

// Objects returns all valid object hashes stored in the DiskStore.
func (s *DiskStore) Objects() ([]Hash, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var hashes []Hash
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 2 {
			continue
		}
		prefix := entry.Name()
		subEntries, err := os.ReadDir(filepath.Join(s.root, prefix))
		if err != nil {
			continue
		}
		for _, subEntry := range subEntries {
			if subEntry.IsDir() {
				continue
			}
			name := subEntry.Name()
			if len(name) != 62 {
				continue
			}
			fullHex := prefix + name
			hb, err := hex.DecodeString(fullHex)
			if err != nil || len(hb) != 32 {
				continue
			}
			var h Hash
			copy(h[:], hb)
			hashes = append(hashes, h)
		}
	}
	return hashes, nil
}

// Stat retrieves metadata about an object on disk.
func (s *DiskStore) Stat(h Hash) (ObjectInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	hexHash := hex.EncodeToString(h[:])
	path := filepath.Join(s.root, hexHash[:2], hexHash[2:])

	fi, err := os.Stat(path)
	if err != nil {
		return ObjectInfo{}, err
	}

	return ObjectInfo{
		Hash:    h,
		Size:    fi.Size(),
		ModTime: fi.ModTime(),
	}, nil
}
