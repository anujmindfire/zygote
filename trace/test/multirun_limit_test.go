package trace_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestReadArchiveFileLimited(t *testing.T) {
	dir := t.TempDir()
	bundlePath := filepath.Join(dir, "sample.zip")

	store := vfs.NewMemStore()
	rec := trace.Record(store)
	if err := rec.World().WriteFile("a.txt", []byte("hello archive limit"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("init")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	size := info.Size()

	// Below limit succeeds for both ImportFile and OpenArchive.
	if _, err := trace.ImportFile(bundlePath, vfs.NewMemStore(), trace.WithMaxArchiveBytes(size+128)); err != nil {
		t.Fatalf("ImportFile below limit failed: %v", err)
	}
	if _, err := trace.OpenArchive(bundlePath, trace.WithMaxArchiveBytes(size+128)); err != nil {
		t.Fatalf("OpenArchive below limit failed: %v", err)
	}

	// Exactly at boundary succeeds.
	if _, err := trace.ImportFile(bundlePath, vfs.NewMemStore(), trace.WithMaxArchiveBytes(size)); err != nil {
		t.Fatalf("ImportFile exact boundary failed: %v", err)
	}
	if _, err := trace.OpenArchive(bundlePath, trace.WithMaxArchiveBytes(size)); err != nil {
		t.Fatalf("OpenArchive exact boundary failed: %v", err)
	}

	// Exceeding limit fails closed with ErrBundleTooLarge.
	if _, err := trace.ImportFile(bundlePath, vfs.NewMemStore(), trace.WithMaxArchiveBytes(size-1)); !errors.Is(err, trace.ErrBundleTooLarge) {
		t.Fatalf("ImportFile exceeding limit: err = %v, want ErrBundleTooLarge", err)
	}
	if _, err := trace.OpenArchive(bundlePath, trace.WithMaxArchiveBytes(size-1)); !errors.Is(err, trace.ErrBundleTooLarge) {
		t.Fatalf("OpenArchive exceeding limit: err = %v, want ErrBundleTooLarge", err)
	}

	// ImportBytes enforces the same archive size limit as ImportFile.
	rawBundle, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle written in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trace.ImportBytes(rawBundle, vfs.NewMemStore(), trace.WithMaxArchiveBytes(size)); err != nil {
		t.Fatalf("ImportBytes exact boundary failed: %v", err)
	}
	if _, err := trace.ImportBytes(rawBundle, vfs.NewMemStore(), trace.WithMaxArchiveBytes(size-1)); !errors.Is(err, trace.ErrBundleTooLarge) {
		t.Fatalf("ImportBytes exceeding limit: err = %v, want ErrBundleTooLarge", err)
	}

	// Directory (non-regular file) rejected cleanly.
	if _, err := trace.ImportFile(dir, vfs.NewMemStore()); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory ImportFile: err = %v, want not a regular file", err)
	}
	if _, err := trace.OpenArchive(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory OpenArchive: err = %v, want not a regular file", err)
	}
}
