package localdir_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/source"
	"github.com/mindfiredigital/zygote/source/localdir"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestLoad_Exclusions(t *testing.T) {
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "good.txt"), []byte("hello"), 0644) //nolint:gosec

	_ = os.MkdirAll(filepath.Join(dir, ".git"), 0755)                              //nolint:gosec
	_ = os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("secret"), 0644) //nolint:gosec

	_ = os.WriteFile(filepath.Join(dir, "big.txt"), make([]byte, 1024), 0644) //nolint:gosec

	adapter := localdir.New(dir)
	adapter.MaxFileSize = 500 // skip big.txt

	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)

	err := adapter.Load(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.ReadFile("good.txt")
	if err != nil {
		t.Fatal("expected good.txt to be loaded")
	}

	_, err = w.ReadFile(".git/config")
	if err == nil {
		t.Fatal("expected .git/config to be skipped")
	}

	_, err = w.ReadFile("big.txt")
	if err == nil {
		t.Fatal("expected big.txt to be skipped")
	}

	if len(adapter.ExcludedPaths) != 1 {
		t.Fatalf("expected 1 excluded path, got %d", len(adapter.ExcludedPaths))
	}
}

func TestApply_Security(t *testing.T) {
	dir := t.TempDir()
	adapter := localdir.New(dir)

	store := vfs.NewMemStore()
	blobHash, err := store.Put([]byte("bad"))
	if err != nil {
		t.Fatal(err)
	}
	maliciousTree := vfs.Tree{{Name: "../escaped.txt", Kind: vfs.KindFile, Mode: 0o644, Size: 3, Hash: blobHash}}
	rootHash, err := store.Put(maliciousTree.Encode())
	if err != nil {
		t.Fatal(err)
	}
	maliciousWorld := vfs.Fork(store, vfs.Snapshot{Root: rootHash})

	err = adapter.Apply(context.Background(), maliciousWorld)
	if !errors.Is(err, source.ErrPathEscape) && !errors.Is(err, vfs.ErrInvalidTree) {
		t.Fatalf("expected source.ErrPathEscape or vfs.ErrInvalidTree for ../escaped.txt, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "escaped.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("escaped.txt must not be created outside root")
	}
}

func TestLoad_ExcludesAndReportsSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Skipf("symlink creation not supported: %v", err)
	}

	adapter := localdir.New(dir)
	w := vfs.NewWorld(vfs.NewMemStore())
	if err := adapter.Load(context.Background(), w); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if _, err := w.ReadFile("link.txt"); err == nil {
		t.Fatal("symlink must not be loaded into world")
	}
	if got, err := w.ReadFile("ok.txt"); err != nil || string(got) != "ok" {
		t.Fatalf("ok.txt = (%q, %v), want (\"ok\", nil)", got, err)
	}
	wantExcluded := filepath.Join(dir, "link.txt")
	if len(adapter.ExcludedPaths) != 1 || adapter.ExcludedPaths[0] != wantExcluded {
		t.Fatalf("expected ExcludedPaths=[%s], got %v", wantExcluded, adapter.ExcludedPaths)
	}
}

func TestLoad_RootNamedBuildAndApplyCDC(t *testing.T) {
	// TC-15: Root directory named "build" must NOT be skipped by default ExcludeGlobs.
	buildRoot := filepath.Join(t.TempDir(), "build")
	if err := os.MkdirAll(buildRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildRoot, "app.go"), []byte("package app"), 0o644); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)
	if err := localdir.New(buildRoot).Load(context.Background(), w); err != nil {
		t.Fatalf("Load root named build: %v", err)
	}
	got, err := w.ReadFile("app.go")
	if err != nil || string(got) != "package app" {
		t.Fatalf("app.go = (%q, %v), want (package app, nil)", got, err)
	}

	// TC-04 end-to-end: Apply must export CDC-chunked files with full original bytes.
	cfg := vfs.DefaultCDCConfig()
	big := make([]byte, cfg.Threshold+2048)
	for i := range big {
		big[i] = byte((i * 17) % 251)
	}
	if err := w.WriteFileChunked("big.bin", big, 0o644, cfg); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if err := localdir.New(outDir).Apply(context.Background(), w); err != nil {
		t.Fatalf("Apply CDC world: %v", err)
	}
	diskBig, err := os.ReadFile(filepath.Join(outDir, "big.bin")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if len(diskBig) != len(big) || string(diskBig) != string(big) {
		t.Fatalf("exported CDC file mismatch: got %d bytes, want %d", len(diskBig), len(big))
	}
}

func TestRoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	_ = os.WriteFile(filepath.Join(srcDir, "test.go"), []byte("package main"), 0644) //nolint:gosec

	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)

	srcAdapter := localdir.New(srcDir)
	if err := srcAdapter.Load(context.Background(), w); err != nil {
		t.Fatal(err)
	}

	// Modify VFS
	_ = w.WriteFile("test.go", []byte("package main\n\nfunc main() {}"), 0644)
	_ = w.WriteFile("new.txt", []byte("new"), 0644)

	dstAdapter := localdir.New(dstDir)
	if err := dstAdapter.Apply(context.Background(), w); err != nil {
		t.Fatal(err)
	}

	b, _ := os.ReadFile(filepath.Join(dstDir, "test.go")) //nolint:gosec
	if string(b) != "package main\n\nfunc main() {}" {
		t.Fatal("Apply did not write correct contents")
	}

	b, _ = os.ReadFile(filepath.Join(dstDir, "new.txt")) //nolint:gosec
	if string(b) != "new" {
		t.Fatal("Apply did not write new file")
	}
}

var _ source.Source = (*localdir.Adapter)(nil)

func TestFidelity(t *testing.T) {
	a := localdir.New(t.TempDir())
	a.MaxFileSize = 1234
	a.ExcludeGlobs = []string{"*.secret", "vendor"}

	f := a.Fidelity()
	if f.Tier != source.TierA {
		t.Fatalf("expected Tier A, got %q", f.Tier)
	}

	joined := strings.Join(f.Limitations, "\n")
	for _, want := range []string{"symlinks", "1234 bytes", "*.secret", "vendor"} {
		if !strings.Contains(joined, want) {
			t.Errorf("limitations missing %q: %v", want, f.Limitations)
		}
	}
}

func TestFidelity_NoExcludeGlobs(t *testing.T) {
	a := localdir.New(t.TempDir())
	a.ExcludeGlobs = nil

	for _, l := range a.Fidelity().Limitations {
		if strings.Contains(l, "FR-7.2") {
			t.Fatalf("unexpected glob limitation: %q", l)
		}
	}
}

func TestApply_RefusesSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	dstDir := t.TempDir()

	// Directory symlink inside dstDir pointing outside dstDir.
	if err := os.Symlink(outside, filepath.Join(dstDir, "escape")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	store := vfs.NewMemStore()
	w := vfs.NewWorld(store)
	if err := w.WriteFile("escape/pwned.txt", []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := localdir.New(dstDir).Apply(context.Background(), w); err == nil {
		t.Fatal("expected Apply to reject symlink directory escape")
	}
	if _, err := os.Stat(filepath.Join(outside, "pwned.txt")); !os.IsNotExist(err) {
		t.Fatalf("symlink escape wrote outside root: stat err = %v", err)
	}

	// File symlink inside dstDir pointing to an outside file.
	dstDir2 := t.TempDir()
	outsideFile := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(outsideFile, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(dstDir2, "link.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	w2 := vfs.NewWorld(vfs.NewMemStore())
	if err := w2.WriteFile("link.txt", []byte("overwritten"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := localdir.New(dstDir2).Apply(context.Background(), w2); err == nil {
		t.Fatal("expected Apply to reject overwriting symlink file")
	}
	got, err := os.ReadFile(outsideFile) //nolint:gosec // test reads file in t.TempDir()
	if err != nil || string(got) != "original" {
		t.Fatalf("outside file was modified via symlink: got=%q err=%v", string(got), err)
	}
}

func TestLoad_BatchMatchesSequentialAndBoundsObjects(t *testing.T) {
	dir := t.TempDir()
	// Create nested directories, executable script, empty directory, and excluded directory.
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "empty_dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: main"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := map[string]struct {
		body []byte
		mode os.FileMode
	}{
		"root.txt":   {[]byte("root"), 0o644},
		"a/run.sh":   {[]byte("#!/bin/sh\necho hi\n"), 0o755},
		"a/b/f1.txt": {[]byte("one"), 0o644},
		"a/b/f2.txt": {[]byte("two"), 0o644},
		"a/b/f3.txt": {[]byte("three"), 0o644},
		"a/b/f4.txt": {[]byte("four"), 0o644},
		"a/b/f5.txt": {[]byte("five"), 0o644},
		"a/b/f6.txt": {[]byte("six"), 0o644},
	}
	for rel, spec := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(p, spec.body, spec.mode); err != nil { //nolint:gosec // test fixture
			t.Fatal(err)
		}
		if err := os.Chmod(p, spec.mode); err != nil {
			t.Fatal(err)
		}
	}

	// Production localdir.Load uses World.ApplyBatch (single bottom-up tree pass).
	batchStore := vfs.NewMemStore()
	batchWorld := vfs.NewWorld(batchStore)
	if err := localdir.New(dir).Load(context.Background(), batchWorld); err != nil {
		t.Fatalf("localdir.Load failed: %v", err)
	}

	// Sequential WriteFile reference world for equivalence verification.
	seqStore := vfs.NewMemStore()
	seqWorld := vfs.NewWorld(seqStore)
	for rel, spec := range files {
		if err := seqWorld.WriteFile(rel, spec.body, uint32(spec.mode)); err != nil { //nolint:gosec // mode bits fit uint32
			t.Fatal(err)
		}
	}

	if batchWorld.Snapshot() != seqWorld.Snapshot() {
		t.Fatalf("snapshot hash mismatch: batch=%x seq=%x", batchWorld.Snapshot().Root, seqWorld.Snapshot().Root)
	}
	if err := vfs.Verify(context.Background(), batchStore, batchWorld.Snapshot()); err != nil {
		t.Fatalf("vfs.Verify failed: %v", err)
	}

	// Batch construction must store strictly fewer objects than sequential WriteFile (no intermediate trees).
	batchObjs, err := batchStore.Objects()
	if err != nil {
		t.Fatal(err)
	}
	seqObjs, err := seqStore.Objects()
	if err != nil {
		t.Fatal(err)
	}
	if len(batchObjs) >= len(seqObjs) {
		t.Fatalf("expected batch store to hold fewer objects than sequential (batch=%d, seq=%d)", len(batchObjs), len(seqObjs))
	}

	// Verify fork, mutate, and diff work cleanly on batch-loaded world.
	forked := vfs.Fork(batchStore, batchWorld.Snapshot())
	if err := forked.WriteFile("a/b/f1.txt", []byte("modified"), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err := vfs.Diff(batchStore, batchWorld.Snapshot(), forked.Snapshot())
	if err != nil || len(changes) != 1 || changes[0].Path != "a/b/f1.txt" || changes[0].Kind != vfs.Modified {
		t.Fatalf("unexpected diff after fork/mutate: changes=%+v err=%v", changes, err)
	}

	// Verify CDC-chunked file stored via ApplyBatch reconstructs identically.
	cdcPayload := make([]byte, 300*1024)
	for i := range cdcPayload {
		cdcPayload[i] = byte(i * 31)
	}
	cdcHash, _, err := vfs.StoreChunked(batchStore, cdcPayload, vfs.DefaultCDCConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := forked.ApplyBatch([]vfs.FileSpec{{Path: "big.bin", Hash: cdcHash, Size: int64(len(cdcPayload)), Mode: 0o644}}); err != nil {
		t.Fatalf("ApplyBatch with CDC file failed: %v", err)
	}
	gotCDC, err := forked.ReadFile("big.bin")
	if err != nil || len(gotCDC) != len(cdcPayload) {
		t.Fatalf("CDC ReadFile = (%d bytes, %v), want (%d, nil)", len(gotCDC), err, len(cdcPayload))
	}
}
