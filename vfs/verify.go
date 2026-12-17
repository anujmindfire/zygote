// Package vfs provides vfs.
package vfs

import (
	"context"
	"errors"
	"strings"
)

var (
	// ErrMissingBlock is returned when a hash reference cannot be resolved in the store.
	ErrMissingBlock = errors.New("missing block in store")
	// ErrCorruptBlock is returned when a retrieved block's content does not match its hash.
	ErrCorruptBlock = errors.New("corrupt block in store (hash mismatch)")
)

type checkedGetter interface {
	getChecked(h Hash) ([]byte, error)
}

type visitedKey struct {
	hash Hash
	kind Kind
}

// Verify checks the cryptographic integrity of a snapshot.
// It recursively ensures that all blocks reachable from the snapshot exist in the store
// and that their contents precisely match their expected BLAKE3 hash.
func Verify(ctx context.Context, store Store, snap Snapshot) error {
	visited := make(map[visitedKey]struct{})
	return verifyNode(ctx, store, snap.Root, KindDir, visited)
}

// VerifySnapshots verifies multiple snapshots while sharing a single visited set so
// objects shared across steps are read, decoded, and hashed at most once.
// On failure, it returns the index of the first failing snapshot and its error;
// on success it returns (-1, nil).
func VerifySnapshots(ctx context.Context, store Store, snaps []Snapshot) (int, error) {
	visited := make(map[visitedKey]struct{})
	for i, snap := range snaps {
		if err := verifyNode(ctx, store, snap.Root, KindDir, visited); err != nil {
			return i, err
		}
	}
	return -1, nil
}

func verifyNode(ctx context.Context, store Store, h Hash, kind Kind, visited map[visitedKey]struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	vk := visitedKey{hash: h, kind: kind}
	if _, ok := visited[vk]; ok {
		return nil // already verified
	}
	visited[vk] = struct{}{}
	if h == EmptyTreeHash && kind == KindDir {
		return nil
	}

	var b []byte
	alreadyHashed := false
	if cg, ok := store.(checkedGetter); ok {
		var err error
		b, err = cg.getChecked(h)
		if err != nil {
			return err
		}
		alreadyHashed = true
	} else {
		var ok bool
		b, ok = getStoreBytes(store, h)
		if !ok {
			return ErrMissingBlock
		}
	}

	// Verify cryptographic integrity (skipped when checkedGetter already verified the digest).
	if !alreadyHashed && sumBLAKE3(b) != h {
		return ErrCorruptBlock
	}

	if kind == KindDir {
		tree, err := DecodeTree(b)
		if err != nil {
			return err
		}

		for _, entry := range tree {
			if entry.Name == "" || entry.Name == "." || entry.Name == ".." || strings.ContainsAny(entry.Name, "/\\\x00") {
				return ErrInvalidTree
			}
			if err := verifyNode(ctx, store, entry.Hash, entry.Kind, visited); err != nil {
				return err
			}
		}
	} else if chunkHashes, ok := DecodeChunkManifest(b); ok {
		for _, ch := range chunkHashes {
			if err := verifyNode(ctx, store, ch, KindFile, visited); err != nil {
				return err
			}
		}
	}

	return nil
}

// Reachable computes the set of all Hash blocks reachable from the given snapshots.
// This is the foundational algorithm for VFS garbage collection.
func Reachable(ctx context.Context, store Store, snaps []Snapshot) (map[Hash]struct{}, error) {
	reachable := make(map[Hash]struct{})
	visited := make(map[visitedKey]struct{})

	for _, snap := range snaps {
		if err := collectReachable(ctx, store, snap.Root, KindDir, reachable, visited); err != nil {
			return nil, err
		}
	}

	return reachable, nil
}

func collectReachable(ctx context.Context, store Store, h Hash, kind Kind, reachable map[Hash]struct{}, visited map[visitedKey]struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	vk := visitedKey{hash: h, kind: kind}
	if _, ok := visited[vk]; ok {
		return nil // already visited
	}
	visited[vk] = struct{}{}
	reachable[h] = struct{}{}
	if h == EmptyTreeHash && kind == KindDir {
		return nil
	}

	b, ok := store.Get(h)
	if !ok {
		return ErrMissingBlock
	}

	if kind == KindDir {
		tree, err := DecodeTree(b)
		if err != nil {
			return err
		}

		for _, entry := range tree {
			if err := collectReachable(ctx, store, entry.Hash, entry.Kind, reachable, visited); err != nil {
				return err
			}
		}
	} else if chunkHashes, ok := DecodeChunkManifest(b); ok {
		for _, ch := range chunkHashes {
			if err := collectReachable(ctx, store, ch, KindFile, reachable, visited); err != nil {
				return err
			}
		}
	}

	return nil
}
