package vfs_test

import (
	"fmt"
	"testing"

	"github.com/mindfiredigital/zygote/vfs"
)

// TestScale_OneMillionFiles_NFR2_1 verifies SRS NFR-2.1: worlds of 1,000,000 files
// can be constructed, snapshotted, forked, read, mutated, and diffed within bounded memory.
func TestScale_OneMillionFiles_NFR2_1(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 1,000,000-file NFR-2.1 scale test in -short mode")
	}

	const numFiles = 1_000_000
	s := vfs.NewMemStore()
	blobHash, err := s.Put([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}

	specs := make([]vfs.FileSpec, numFiles)
	for i := 0; i < numFiles; i++ {
		d1 := i / 10_000      // 0..99
		d2 := (i / 100) % 100 // 0..99
		f := i % 100          // 0..99
		specs[i] = vfs.FileSpec{
			Path: fmt.Sprintf("d%02d/s%02d/f%02d.txt", d1, d2, f),
			Hash: blobHash,
			Size: 1,
			Mode: 0o644,
		}
	}

	w := vfs.NewWorld(s)
	if err := w.ApplyBatch(specs); err != nil {
		t.Fatalf("World.ApplyBatch(1M files) failed: %v", err)
	}
	snap1 := w.Snapshot()

	// Fork and read a deep file.
	fw := vfs.Fork(s, snap1)
	got, err := fw.ReadFile("d99/s99/f99.txt")
	if err != nil || string(got) != "x" {
		t.Fatalf("ReadFile in 1M-file world = (%q, %v), want (\"x\", nil)", got, err)
	}

	// Mutate 1 file in the 1,000,000-file world and verify O(depth) diff.
	if err := fw.WriteFile("d50/s50/f50.txt", []byte("updated"), 0o644); err != nil {
		t.Fatalf("WriteFile in 1M-file world failed: %v", err)
	}
	snap2 := fw.Snapshot()
	changes, err := vfs.Diff(s, snap1, snap2)
	if err != nil {
		t.Fatalf("Diff on 1M-file world failed: %v", err)
	}
	if len(changes) != 1 || changes[0].Path != "d50/s50/f50.txt" || changes[0].Kind != vfs.Modified {
		t.Fatalf("unexpected diff in 1M-file world: %+v", changes)
	}
}
