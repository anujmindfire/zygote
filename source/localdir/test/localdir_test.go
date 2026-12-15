package localdir_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfire-test/zygote/source"
	"github.com/mindfire-test/zygote/source/localdir"
	"github.com/mindfire-test/zygote/vfs"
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
	w := vfs.NewWorld(store)

	// Inject a malicious path into the VFS directly
	err := w.WriteFile("../escaped.txt", []byte("bad"), 0644)
	_ = err

	_ = w.WriteFile("normal.txt", []byte("ok"), 0644)
	err = adapter.Apply(context.Background(), w)
	if err != nil {
		t.Fatal(err)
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
