// Package vfs provides vfs.
package vfs

import (
	"encoding/hex"
	"fmt"
	"time"
)

// Hash is a 32-byte BLAKE3 root hash.
type Hash [32]byte

// ParseHash decodes a 64-character hexadecimal string into a 32-byte BLAKE3 Hash.
func ParseHash(s string) (Hash, error) {
	var h Hash
	if len(s) != len(h)*2 {
		return h, fmt.Errorf("invalid hash length: got %d hex chars, want %d", len(s), len(h)*2)
	}
	if _, err := hex.Decode(h[:], []byte(s)); err != nil {
		return Hash{}, fmt.Errorf("invalid hex hash: %w", err)
	}
	return h, nil
}

// Snapshot represents a world state at a point in time.
type Snapshot struct {
	Root Hash
}

// ObjectInfo contains metadata for an object in a Store.
type ObjectInfo struct {
	Hash    Hash
	Size    int64
	ModTime time.Time
}

// Store is the content-addressed object store interface.
type Store interface {
	Put(b []byte) (Hash, error)
	Get(h Hash) (b []byte, ok bool)
	Delete(h Hash) error
	Objects() ([]Hash, error)
	Stat(h Hash) (ObjectInfo, error)
}

// Kind represents the type of a filesystem entry.
type Kind uint8

const (
	// KindFile indicates file.
	KindFile Kind = 0
	// KindDir indicates dir.
	KindDir Kind = 1
)

// Entry represents a single file or directory in a tree.
type Entry struct {
	Name string
	Kind Kind
	Hash Hash
	Mode uint32
	Size int64
}

// ChangeKind represents the type of change between two worlds.
type ChangeKind uint8

const (
	// Added indicates added.
	Added ChangeKind = iota
	// Modified indicates modified.
	Modified
	// Deleted indicates deleted.
	Deleted
)

// Change represents a change between two worlds.
type Change struct {
	Path string
	Kind ChangeKind
	From Hash
	To   Hash
}
