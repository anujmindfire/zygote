package vfs_test

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/mindfiredigital/zygote/vfs"
)

func TestWorld_FS(t *testing.T) {
	s := vfs.NewMemStore()
	w := vfs.NewWorld(s)

	err := w.WriteFile("a/b/c.txt", []byte("hello world"), 0o644)
	if err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	err = fstest.TestFS(w, "a/b/c.txt")
	if err != nil {
		t.Fatalf("TestFS failed: %v", err)
	}
}

func TestSnapshotIsContentAddressed(t *testing.T) {
	s := vfs.NewMemStore()

	w1 := vfs.NewWorld(s)
	_ = w1.WriteFile("file1.txt", []byte("1"), 0o644)
	_ = w1.WriteFile("file2.txt", []byte("2"), 0o644)

	w2 := vfs.NewWorld(s)
	_ = w2.WriteFile("file2.txt", []byte("2"), 0o644)
	_ = w2.WriteFile("file1.txt", []byte("1"), 0o644)

	snap1 := w1.Snapshot()
	snap2 := w2.Snapshot()

	if snap1.Root != snap2.Root {
		t.Fatalf("snapshots should be identical regardless of write order")
	}
}

func TestDiff(t *testing.T) {
	s := vfs.NewMemStore()

	w1 := vfs.NewWorld(s)
	_ = w1.WriteFile("a/b/c.txt", []byte("1"), 0o644)
	_ = w1.WriteFile("a/b/d.txt", []byte("2"), 0o644)
	snap1 := w1.Snapshot()

	w2 := vfs.Fork(s, snap1)
	_ = w2.WriteFile("a/b/c.txt", []byte("3"), 0o644) // modify
	_ = w2.Remove("a/b/d.txt")                        // delete
	_ = w2.WriteFile("a/e.txt", []byte("4"), 0o644)   // add
	snap2 := w2.Snapshot()

	changes, err := vfs.Diff(s, snap1, snap2)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}

	if len(changes) != 3 {
		t.Fatalf("expected 3 changes, got %d", len(changes))
	}
}

func TestDecodeTree_RejectsOversizedCount(t *testing.T) {
	// Malformed 4-byte header claiming 0xffffffff entries must fail without allocating.
	if _, err := vfs.DecodeTree([]byte{0xff, 0xff, 0xff, 0xff}); !errors.Is(err, vfs.ErrInvalidTree) {
		t.Fatalf("expected ErrInvalidTree, got %v", err)
	}
	got, err := vfs.DecodeTree([]byte{0, 0, 0, 0})
	if err != nil || len(got) != 0 {
		t.Fatalf("empty DecodeTree = (%v, %v), want (nil/empty, nil)", got, err)
	}
}
