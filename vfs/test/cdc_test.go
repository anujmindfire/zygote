package vfs_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"math/rand"
	"testing"

	"github.com/mindfiredigital/zygote/vfs"
)

func TestCDCOneLineEditDeduplicatesChunks(t *testing.T) {
	// Generate a 1 MiB deterministic pseudo-random file.
	rng := rand.New(rand.NewSource(42)) //nolint:gosec
	orig := make([]byte, 1<<20)
	for i := range orig {
		orig[i] = byte(rng.Intn(256))
	}

	// Make a small edit in the middle (insert 32 bytes, shifting the rest of the file).
	edited := make([]byte, 0, len(orig)+32)
	edited = append(edited, orig[:len(orig)/2]...)
	edited = append(edited, []byte("one-line-edit-inserted-in-middle")...)
	edited = append(edited, orig[len(orig)/2:]...)

	store := vfs.NewMemStore()
	cfg := vfs.DefaultCDCConfig()

	_, h1, err := vfs.StoreChunked(store, orig, cfg)
	if err != nil {
		t.Fatalf("StoreChunked orig: %v", err)
	}
	_, h2, err := vfs.StoreChunked(store, edited, cfg)
	if err != nil {
		t.Fatalf("StoreChunked edited: %v", err)
	}

	set1 := make(map[vfs.Hash]struct{}, len(h1))
	for _, h := range h1 {
		set1[h] = struct{}{}
	}
	shared := 0
	for _, h := range h2 {
		if _, ok := set1[h]; ok {
			shared++
		}
	}
	if len(h2) < 4 {
		t.Fatalf("expected multiple CDC chunks for 1 MiB file, got %d", len(h2))
	}
	ratio := float64(shared) / float64(len(h2))
	if ratio < 0.75 {
		t.Fatalf("expected >=75%% chunk reuse after 1-line insertion, got %.1f%% (%d/%d)", ratio*100, shared, len(h2))
	}
}

func TestWorldWriteFileChunkedVerifyAndReachable(t *testing.T) {
	ctx := context.Background()
	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)

	rng := rand.New(rand.NewSource(7)) //nolint:gosec
	big := make([]byte, 512<<10)
	for i := range big {
		big[i] = byte(rng.Intn(256))
	}

	cfg := vfs.DefaultCDCConfig()
	if err := w.WriteFileChunked("data/large.bin", big, 0o644, cfg); err != nil {
		t.Fatalf("WriteFileChunked: %v", err)
	}
	if err := w.WriteFileChunked("data/small.txt", []byte("tiny"), 0o644, cfg); err != nil {
		t.Fatalf("WriteFileChunked small: %v", err)
	}

	gotBig, err := w.ReadFile("data/large.bin")
	if err != nil {
		t.Fatalf("ReadFile large: %v", err)
	}
	if !bytes.Equal(gotBig, big) {
		t.Fatalf("reassembled large file mismatch: got %d bytes, want %d", len(gotBig), len(big))
	}
	gotSmall, err := w.ReadFile("data/small.txt")
	if err != nil || string(gotSmall) != "tiny" {
		t.Fatalf("ReadFile small = (%q, %v), want (tiny, nil)", gotSmall, err)
	}

	snap := w.Snapshot()
	if err := vfs.Verify(ctx, store, snap); err != nil {
		t.Fatalf("Verify chunked world: %v", err)
	}
	reach, err := vfs.Reachable(ctx, store, []vfs.Snapshot{snap})
	if err != nil {
		t.Fatalf("Reachable: %v", err)
	}
	// Expect root tree + data tree + small blob + manifest + multiple CDC chunks.
	if len(reach) < 6 {
		t.Fatalf("expected >=6 reachable objects including CDC chunks, got %d", len(reach))
	}

	// TC-04: fs.FS Open / fs.ReadFile must transparently reassemble CDC-chunked files.
	fsBytes, err := fs.ReadFile(w, "data/large.bin")
	if err != nil {
		t.Fatalf("fs.ReadFile large CDC file: %v", err)
	}
	if !bytes.Equal(fsBytes, big) {
		t.Fatalf("fs.ReadFile CDC mismatch: got %d bytes, want %d", len(fsBytes), len(big))
	}

	// Boundary checks: empty file, Threshold-1, Threshold, Threshold+1.
	for _, tc := range []struct {
		name string
		size int
	}{
		{"empty.bin", 0},
		{"below.bin", cfg.Threshold - 1},
		{"exact.bin", cfg.Threshold},
		{"above.bin", cfg.Threshold + 1},
	} {
		data := make([]byte, tc.size)
		for i := range data {
			data[i] = byte((i * 31) % 251)
		}
		if err := w.WriteFileChunked(tc.name, data, 0o644, cfg); err != nil {
			t.Fatalf("WriteFileChunked(%s): %v", tc.name, err)
		}
		got, err := fs.ReadFile(w, tc.name)
		if err != nil {
			t.Fatalf("fs.ReadFile(%s): %v", tc.name, err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("fs.ReadFile(%s) mismatch: got %d bytes, want %d", tc.name, len(got), len(data))
		}
	}
}

func TestReadChunkedMissingChunk(t *testing.T) {
	store := vfs.NewMemStore()
	missingHash := vfs.Hash{1, 2, 3}
	manifest := vfs.EncodeChunkManifest([]vfs.Hash{missingHash})
	mh, err := store.Put(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vfs.ReadChunked(store, mh); !errors.Is(err, vfs.ErrMissingBlock) {
		t.Fatalf("expected ErrMissingBlock, got %v", err)
	}
}
