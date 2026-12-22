package vfs_test

import (
	"context"
	"encoding/hex"
	"os"
	"testing"

	"github.com/mindfiredigital/zygote/vfs"
)

func TestVerifyAndReachable(t *testing.T) {
	store := vfs.NewMemStore()
	world := vfs.NewWorld(store)

	// Create some files
	err := world.WriteFile("a/b/c.txt", []byte("hello"), 0o644)
	if err != nil {
		t.Fatalf("failed to write: %v", err)
	}
	err = world.WriteFile("a/b/d.txt", []byte("world"), 0o644)
	if err != nil {
		t.Fatalf("failed to write: %v", err)
	}

	snap := world.Snapshot()
	ctx := context.Background()

	// 1. Verify successful
	if err := vfs.Verify(ctx, store, snap); err != nil {
		t.Fatalf("expected verify to pass, got: %v", err)
	}

	// 2. Reachable blocks
	reachable, err := vfs.Reachable(ctx, store, []vfs.Snapshot{snap})
	if err != nil {
		t.Fatalf("failed to compute reachable: %v", err)
	}
	// Root, a, b, c.txt, d.txt => 5 blocks
	if len(reachable) != 5 {
		t.Errorf("expected 5 reachable blocks, got %d", len(reachable))
	}

	// 3. Test missing block
	// We will manually construct a bad store that is missing a block
	badStore := vfs.NewMemStore()
	_, _ = badStore.Put(vfs.Tree{}.Encode()) // empty tree
	_ = vfs.NewWorld(badStore)

	// Create a valid snapshot in the real store
	hashC, _ := store.Put([]byte("hello"))
	treeB := vfs.Tree{{Name: "c.txt", Kind: vfs.KindFile, Hash: hashC, Mode: 0o644, Size: 5}}
	hashB, _ := store.Put(treeB.Encode())

	// But in badStore we only put treeB, leaving hashC missing
	_, _ = badStore.Put(treeB.Encode())
	badSnap := vfs.Snapshot{Root: hashB}

	if err := vfs.Verify(ctx, badStore, badSnap); err != vfs.ErrMissingBlock {
		t.Errorf("expected ErrMissingBlock, got %v", err)
	}
}

func TestDecodeTreeRejectsMalformedEntries(t *testing.T) {
	valid := (vfs.Tree{{Name: "ok.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 1}}).Encode()

	decodeCases := []struct {
		name string
		raw  []byte
	}{
		{
			name: "trailing garbage bytes",
			raw:  append(append([]byte(nil), valid...), 0xde, 0xad),
		},
		{
			name: "invalid entry kind",
			raw:  (vfs.Tree{{Name: "badkind.txt", Kind: vfs.Kind(2), Mode: 0o644, Size: 1}}).Encode(),
		},
		{
			name: "empty entry name",
			raw:  (vfs.Tree{{Name: "", Kind: vfs.KindFile, Mode: 0o644, Size: 1}}).Encode(),
		},
		{
			name: "unsorted entries",
			raw: (vfs.Tree{
				{Name: "b.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 1},
				{Name: "a.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 1},
			}).Encode(),
		},
		{
			name: "duplicate entries",
			raw: (vfs.Tree{
				{Name: "dup.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 1},
				{Name: "dup.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 2},
			}).Encode(),
		},
		{
			name: "backslash in name",
			raw:  (vfs.Tree{{Name: `a\b`, Kind: vfs.KindFile, Mode: 0o644, Size: 1}}).Encode(),
		},
		{
			name: "nul byte in name",
			raw:  (vfs.Tree{{Name: "a\x00b", Kind: vfs.KindFile, Mode: 0o644, Size: 1}}).Encode(),
		},
		{
			name: "invalid utf8 in name",
			raw:  (vfs.Tree{{Name: string([]byte{0xff, 0xfe}), Kind: vfs.KindFile, Mode: 0o644, Size: 1}}).Encode(),
		},
		{
			name: "negative size",
			raw:  (vfs.Tree{{Name: "neg.txt", Kind: vfs.KindFile, Mode: 0o644, Size: -1}}).Encode(),
		},
		{
			name: "non-zero dir size",
			raw:  (vfs.Tree{{Name: "dir", Kind: vfs.KindDir, Mode: 0o755, Size: 10}}).Encode(),
		},
	}

	for _, tc := range decodeCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := vfs.DecodeTree(tc.raw); err != vfs.ErrInvalidTree {
				t.Fatalf("DecodeTree(%s) = %v, want ErrInvalidTree", tc.name, err)
			}
		})
	}

	verifyNames := []string{".", "..", "a/b"}
	for _, badName := range verifyNames {
		t.Run("decode_and_verify_"+badName, func(t *testing.T) {
			store := vfs.NewMemStore()
			blobHash, err := store.Put([]byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			encoded := (vfs.Tree{{Name: badName, Kind: vfs.KindFile, Mode: 0o644, Size: 1, Hash: blobHash}}).Encode()
			if _, err := vfs.DecodeTree(encoded); err != vfs.ErrInvalidTree {
				t.Fatalf("DecodeTree(%q) = %v, want ErrInvalidTree", badName, err)
			}
			rootHash, err := store.Put(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if err := vfs.Verify(context.Background(), store, vfs.Snapshot{Root: rootHash}); err != vfs.ErrInvalidTree {
				t.Fatalf("Verify(%q) = %v, want ErrInvalidTree", badName, err)
			}
		})
	}
}

func TestDiskStore_CorruptBlockSurfacesErrCorruptBlock(t *testing.T) {
	dir := t.TempDir()
	store, err := vfs.NewDiskStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := vfs.NewWorld(store)
	if err := w.WriteFile("a.txt", []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := w.Snapshot()
	// Corrupt the blob file on disk.
	blobHash, err := store.Put([]byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	hexH := hex.EncodeToString(blobHash[:])
	objPath := dir + "/" + hexH[:2] + "/" + hexH[2:]
	if err := os.Chmod(objPath, 0o644); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	if err := os.WriteFile(objPath, []byte("corrupted!"), 0o444); err != nil { //nolint:gosec
		t.Fatal(err)
	}

	err = vfs.Verify(context.Background(), store, snap)
	if err != vfs.ErrCorruptBlock {
		t.Fatalf("Verify on corrupt DiskStore object = %v, want ErrCorruptBlock", err)
	}
}

func TestDiskStore_PutSetCompressionConcurrentRace(t *testing.T) {
	store, err := vfs.NewDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			store.SetCompression(i%2 == 0)
		}
	}()
	for i := 0; i < 100; i++ {
		if _, err := store.Put([]byte("concurrent-payload-" + string(rune('a'+i%26)))); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

func TestDiff_ModeOnlyAndDirFileTransitions(t *testing.T) {
	s := vfs.NewMemStore()
	w1 := vfs.NewWorld(s)
	if err := w1.WriteFile("script.sh", []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w1.WriteFile("swap/child.txt", []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap1 := w1.Snapshot()

	w2 := vfs.Fork(s, snap1)
	// Mode-only change (identical content, different mode).
	if err := w2.WriteFile("script.sh", []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Dir -> file transition: remove dir subtree and create file with same name.
	if err := w2.Remove("swap/child.txt"); err != nil {
		t.Fatal(err)
	}
	if err := w2.WriteFile("swap", []byte("now-a-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap2 := w2.Snapshot()

	changes, err := vfs.Diff(s, snap1, snap2)
	if err != nil {
		t.Fatalf("Diff failed: %v", err)
	}
	var sawModeMod, sawDelChild, sawAddSwap bool
	for _, c := range changes {
		if c.Path == "script.sh" && c.Kind == vfs.Modified {
			sawModeMod = true
		}
		if c.Path == "swap/child.txt" && c.Kind == vfs.Deleted {
			sawDelChild = true
		}
		if c.Path == "swap" && c.Kind == vfs.Added {
			sawAddSwap = true
		}
	}
	if !sawModeMod || !sawDelChild || !sawAddSwap {
		t.Fatalf("unexpected diff changes: %+v (mode=%v del=%v add=%v)", changes, sawModeMod, sawDelChild, sawAddSwap)
	}
}

func TestParseHashAndVerifySnapshots(t *testing.T) {
	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)
	if err := w.WriteFile("a.txt", []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap1 := w.Snapshot()
	if err := w.WriteFile("b.txt", []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap2 := w.Snapshot()

	rootHex := hex.EncodeToString(snap1.Root[:])
	got, err := vfs.ParseHash(rootHex)
	if err != nil || got != snap1.Root {
		t.Fatalf("ParseHash(%q) = (%v, %v), want %v", rootHex, got, err, snap1.Root)
	}
	for _, bad := range []string{"", "deadbeef", rootHex + "00", "zzzz" + rootHex[4:]} {
		if _, err := vfs.ParseHash(bad); err == nil {
			t.Fatalf("expected ParseHash(%q) to fail", bad)
		}
	}

	idx, err := vfs.VerifySnapshots(context.Background(), store, []vfs.Snapshot{snap1, snap2})
	if err != nil || idx != -1 {
		t.Fatalf("VerifySnapshots valid = (%d, %v), want (-1, nil)", idx, err)
	}

	var missing vfs.Hash
	missing[0] = 0xAA
	idx, err = vfs.VerifySnapshots(context.Background(), store, []vfs.Snapshot{snap1, {Root: missing}, snap2})
	if err == nil || idx != 1 {
		t.Fatalf("VerifySnapshots missing = (%d, %v), want (1, err)", idx, err)
	}
}
