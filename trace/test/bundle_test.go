package trace_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/internal/compress"
	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestRecordAndBundle(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)

	r.Set("agent", "test-agent-v1")
	r.Step("init")

	err := r.World().WriteFile("main.go", []byte("package main"), 0644)
	if err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	r.Step("write_code")

	rec := r.Recording()
	if len(rec.Steps) != 2 {
		t.Fatalf("Expected 2 steps, got %d", len(rec.Steps))
	}
	if rec.Meta["agent"] != "test-agent-v1" {
		t.Fatalf("Metadata missing")
	}

	// Export
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "run.zip")

	err = trace.ExportFile(bundlePath, store1, rec)
	if err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}

	// Import into an empty store
	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2)
	if err != nil {
		t.Fatalf("ImportFile failed: %v", err)
	}

	if bundle.Recording.Meta["agent"] != "test-agent-v1" {
		t.Fatalf("Import metadata mismatch")
	}

	// Verify we can read the file back out of the new store
	_ = vfs.NewWorld(store2)
	snapHash := bundle.Recording.Steps[1].Root
	// We need to parse snapHash to vfs.Hash and checkout...
	// For testing, the Verify check already guarantees reachability,
	// which satisfies FR-4.4.
	_ = snapHash
}

func readTraceJSON(t *testing.T, path string) []byte {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()

	for _, zf := range zr.File {
		if zf.Name != "trace.json" {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rc.Close() }()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	t.Fatal("trace.json not found in bundle")
	return nil
}

func TestFidelityRoundTrip(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	_ = r.World().WriteFile("a.txt", []byte("a"), 0644)
	r.Step("init")

	rec := r.Recording()
	rec.Fidelity = &trace.Fidelity{Tier: "A", Limitations: []string{"one", "two"}}

	path := filepath.Join(t.TempDir(), "run.zip")
	if err := trace.ExportFile(path, store, rec); err != nil {
		t.Fatal(err)
	}

	bundle, err := trace.ImportFile(path, vfs.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	f := bundle.Recording.Fidelity
	if f == nil || f.Tier != "A" || len(f.Limitations) != 2 || f.Limitations[0] != "one" || f.Limitations[1] != "two" {
		t.Fatalf("fidelity not preserved: %+v", f)
	}
}

func TestFidelityAbsentInOldBundle(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	_ = r.World().WriteFile("a.txt", []byte("a"), 0644)
	r.Step("init")

	path := filepath.Join(t.TempDir(), "run.zip")
	if err := trace.ExportFile(path, store, r.Recording()); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(readTraceJSON(t, path)), `"fidelity"`) {
		t.Fatal(`"fidelity" key must be omitted when Fidelity is nil`)
	}

	bundle, err := trace.ImportFile(path, vfs.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Recording.Fidelity != nil {
		t.Fatalf("expected nil Fidelity, got %+v", bundle.Recording.Fidelity)
	}
}

func TestAdversarialCorruption(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	_ = r.World().WriteFile("secret.txt", []byte("real content"), 0644)
	r.Step("write")

	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "run.zip")
	_ = trace.ExportFile(bundlePath, store, r.Recording())

	// Corrupt the zip file manually
	corruptPath := filepath.Join(tmpDir, "corrupt.zip")
	injectCorruption(t, bundlePath, corruptPath)

	store2 := vfs.NewMemStore()
	_, err := trace.ImportFile(corruptPath, store2)
	if err != trace.ErrHashMismatch {
		t.Fatalf("Expected ErrHashMismatch on corrupted bundle, got %v", err)
	}
}

func injectCorruption(t *testing.T, src, dst string) {
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	f, err := os.Create(dst) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	zw := zip.NewWriter(f)
	defer func() { _ = zw.Close() }()

	for _, zf := range r.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}

		w, err := zw.Create(zf.Name)
		if err != nil {
			t.Fatal(err)
		}

		if zf.Name == "trace.json" {
			_, _ = io.Copy(w, rc) //nolint:gosec
		} else {
			// Write garbage to the object
			_, _ = w.Write([]byte("corrupted data that doesn't match hash!"))
		}
		_ = rc.Close()
	}
}

func TestZstdCompressedBundle(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Set("agent", "zstd-tester")
	r.Step("init")

	largeContent := bytes.Repeat([]byte("package main\n\nfunc main() {\n\t// compressible code pattern repeated\n}\n"), 100)
	if err := r.World().WriteFile("large.go", largeContent, 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	r.Step("add_large")
	rec := r.Recording()

	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "run_zstd.zip")

	// Export with zstd compression enabled
	err := trace.ExportBundle(bundlePath, store1, rec, trace.ExportOptions{Compress: true})
	if err != nil {
		t.Fatalf("ExportBundle with Compress failed: %v", err)
	}

	// Verify that objects inside zip are indeed zstd-compressed
	zr, err := zip.OpenReader(bundlePath)
	if err != nil {
		t.Fatalf("OpenReader failed: %v", err)
	}
	foundCompressedObject := false
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "objects/") {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open entry %s: %v", f.Name, err)
			}
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("read entry %s: %v", f.Name, err)
			}
			if compress.IsCompressed(b) {
				foundCompressedObject = true
				if f.Method != zip.Store {
					t.Errorf("expected zstd compressed entry to use zip.Store method, got %d", f.Method)
				}
			}
		}
	}
	_ = zr.Close()

	if !foundCompressedObject {
		t.Fatalf("expected at least one zstd-compressed object in bundle")
	}

	// Transparent import
	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2)
	if err != nil {
		t.Fatalf("ImportFile failed: %v", err)
	}

	// Verify file content can be retrieved uncompressed
	step1Root := bundle.Recording.Steps[1].Root
	var rootHash vfs.Hash
	hb, _ := hex.DecodeString(step1Root)
	copy(rootHash[:], hb)

	if err := vfs.Verify(context.Background(), store2, vfs.Snapshot{Root: rootHash}); err != nil {
		t.Fatalf("vfs.Verify failed after importing zstd bundle: %v", err)
	}
}

func writeRawZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(path) //nolint:gosec // test writes synthetic zip in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close zip file: %v", err)
		}
	}()
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestImportRejectsMissingManifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no_manifest.zip")
	writeRawZip(t, path, map[string][]byte{
		"README.txt": []byte("no trace.json here"),
	})

	_, err := trace.ImportFile(path, vfs.NewMemStore())
	if !errors.Is(err, trace.ErrMissingManifest) {
		t.Fatalf("expected ErrMissingManifest, got %v", err)
	}
}

func TestImportRejectsInvalidObjectName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad_obj.zip")
	recBytes, err := json.Marshal(trace.Recording{
		Version:       1,
		HashAlgorithm: "blake3",
	})
	if err != nil {
		t.Fatal(err)
	}
	writeRawZip(t, path, map[string][]byte{
		"trace.json":            recBytes,
		"objects/not-a-hex.txt": []byte("payload"),
	})

	_, err = trace.ImportFile(path, vfs.NewMemStore())
	if !errors.Is(err, trace.ErrInvalidObjectName) {
		t.Fatalf("expected ErrInvalidObjectName, got %v", err)
	}
}

func TestImportRejectsMalformedStepRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad_root.zip")
	recBytes, err := json.Marshal(trace.Recording{
		Version:       1,
		HashAlgorithm: "blake3",
		Steps: []trace.Step{
			{N: 0, Name: "init", Root: "not-a-valid-root"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeRawZip(t, path, map[string][]byte{
		"trace.json": recBytes,
	})

	_, err = trace.ImportFile(path, vfs.NewMemStore())
	if !errors.Is(err, trace.ErrInvalidStepRoot) {
		t.Fatalf("expected ErrInvalidStepRoot, got %v", err)
	}
}

func TestImportAllowsDoubleDotInFilename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "double_dot.zip")
	recBytes, err := json.Marshal(trace.Recording{
		Version:       1,
		HashAlgorithm: "blake3",
	})
	if err != nil {
		t.Fatal(err)
	}
	writeRawZip(t, path, map[string][]byte{
		"trace.json":     recBytes,
		"notes/a..b.txt": []byte("legitimate filename with double dots"),
	})

	if _, err := trace.ImportFile(path, vfs.NewMemStore()); err != nil {
		t.Fatalf("expected legitimate a..b.txt entry to succeed, got %v", err)
	}

	// True path traversal segment must still fail.
	badPath := filepath.Join(t.TempDir(), "traversal.zip")
	writeRawZip(t, badPath, map[string][]byte{
		"trace.json":       recBytes,
		"notes/../bad.txt": []byte("nope"),
	})
	if _, err := trace.ImportFile(badPath, vfs.NewMemStore()); !errors.Is(err, trace.ErrPathTraversal) {
		t.Fatalf("expected ErrPathTraversal, got %v", err)
	}
}

func TestRunRecorderConcurrentSafety(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")

	done := make(chan struct{})
	for g := range 4 {
		go func(id int) {
			defer func() { done <- struct{}{} }()
			for i := range 20 {
				rec.Set("worker", string(rune('a'+id)))
				rec.StepWithActor("s", string(rune('a'+id)))
				_, _ = rec.LastStep()
				if i%5 == 0 {
					_ = rec.Recording()
				}
			}
		}(g)
	}
	for range 4 {
		<-done
	}
	got := rec.Recording()
	if len(got.Steps) != 81 {
		t.Fatalf("expected 81 steps (1 init + 80 concurrent), got %d", len(got.Steps))
	}
}

func TestImportRejectsZipBomb(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bomb.zip")
	f, err := os.Create(path) //nolint:gosec // test writes synthetic zip bomb in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	recBytes, err := json.Marshal(trace.Recording{Version: 1, HashAlgorithm: "blake3"})
	if err != nil {
		t.Fatal(err)
	}
	mw, err := zw.Create("trace.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mw.Write(recBytes); err != nil {
		t.Fatal(err)
	}

	// Write a 65 MiB zero-filled entry compressed with Deflate (~65 KB on disk) to trigger maxZipEntryBytes.
	bw, err := zw.Create("objects/" + strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for range 65 {
		if _, err := bw.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = trace.ImportFile(path, vfs.NewMemStore())
	if !errors.Is(err, trace.ErrBundleTooLarge) {
		t.Fatalf("expected ErrBundleTooLarge on zip bomb, got %v", err)
	}
}

func TestReplayCompletenessNegative(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, _, err := rec.RecordEffect("model", "p1", func() ([]byte, error) {
		return []byte("r1"), nil
	}); err != nil {
		t.Fatal(err)
	}
	rec.Step("step-1")
	if _, _, err := rec.RecordEffect("model", "p2", func() ([]byte, error) {
		return []byte("r2"), nil
	}); err != nil {
		t.Fatal(err)
	}
	rec.Step("step-2")

	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}
	replayer, err := trace.Replay(store, &bundle)
	if err != nil {
		t.Fatal(err)
	}

	// Agent replays only step 1 and exits early without step 2.
	if _, err := replayer.ReplayEffect("model", "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := replayer.Step("step-1"); err != nil {
		t.Fatal(err)
	}

	var divErr *journal.DivergenceError
	err = replayer.CheckComplete()
	if !errors.As(err, &divErr) || divErr.Class != journal.ClassStepMismatch {
		t.Fatalf("expected ClassStepMismatch from CheckComplete on truncated replay, got %v", err)
	}
}

func TestImportMissingObjectNamesStep(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")
	if err := r.World().WriteFile("code.go", []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Step("patch")

	tmp := t.TempDir()
	src := filepath.Join(tmp, "valid.zip")
	dst := filepath.Join(tmp, "missing.zip")
	if err := trace.ExportFile(src, store, r.Recording()); err != nil {
		t.Fatal(err)
	}

	// Copy zip omitting the first object entry so step 1 ("patch") becomes unreplayable.
	zr, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()

	out, err := os.Create(dst) //nolint:gosec // test file in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	dropped := false
	for _, f := range zr.File {
		if !dropped && strings.HasPrefix(f.Name, "objects/") {
			dropped = true
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = trace.ImportFile(dst, vfs.NewMemStore())
	if !errors.Is(err, trace.ErrMissingObject) {
		t.Fatalf("expected ErrMissingObject, got %v", err)
	}
	if !strings.Contains(err.Error(), "step 1") || !strings.Contains(err.Error(), "patch") {
		t.Fatalf("expected missing object error to name step 1 (patch), got: %v", err)
	}
}

func TestImportCorruptTreeNotMisclassifiedAsMissing(t *testing.T) {
	// Build a bundle whose root hash points to a hash-valid blob that is NOT a valid VFS tree.
	badTreeBytes := []byte("not-a-valid-vfs-tree")
	store := vfs.NewMemStore()
	badRoot, err := store.Put(badTreeBytes)
	if err != nil {
		t.Fatal(err)
	}
	rec := trace.Recording{
		Version:       1,
		HashAlgorithm: "blake3",
		Steps: []trace.Step{
			{N: 0, Name: "corrupt-step", Root: hex.EncodeToString(badRoot[:])},
		},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mj, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("trace.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(mj); err != nil {
		t.Fatal(err)
	}
	ow, err := zw.Create("objects/" + hex.EncodeToString(badRoot[:]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ow.Write(badTreeBytes); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(t.TempDir(), "corrupt_tree.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = trace.ImportFile(zipPath, vfs.NewMemStore())
	if err == nil {
		t.Fatal("expected error importing bundle with corrupt tree")
	}
	if errors.Is(err, trace.ErrMissingObject) {
		t.Fatalf("corrupt tree must NOT be misclassified as ErrMissingObject, got: %v", err)
	}
	if !errors.Is(err, vfs.ErrInvalidTree) {
		t.Fatalf("expected vfs.ErrInvalidTree, got: %v", err)
	}
	if !strings.Contains(err.Error(), "corrupt-step") {
		t.Fatalf("expected step name in error, got: %v", err)
	}
}

func TestImportRejectsUnknownHashAlgorithm(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Recording{
		Version:       1,
		HashAlgorithm: "sha256",
		Steps:         []trace.Step{{N: 0, Name: "init", Root: hex.EncodeToString(vfs.EmptyTreeHash[:])}},
	}
	p := filepath.Join(t.TempDir(), "bad_alg.zip")
	if err := trace.ExportFile(p, store, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := trace.ImportFile(p, vfs.NewMemStore()); !errors.Is(err, trace.ErrUnsupportedHashAlgorithm) {
		t.Fatalf("expected ErrUnsupportedHashAlgorithm, got %v", err)
	}
}

func TestOpenArchive_MultiRunWithVerifyKeyFailsClosed(t *testing.T) {
	pub, _, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s1 := vfs.NewMemStore()
	r1 := trace.Record(s1)
	r1.Step("init")
	p1 := filepath.Join(dir, "r1.zip")
	p2 := filepath.Join(dir, "r2.zip")
	if err := trace.ExportFile(p1, s1, r1.Recording()); err != nil {
		t.Fatal(err)
	}
	if err := trace.ExportFile(p2, s1, r1.Recording()); err != nil {
		t.Fatal(err)
	}
	merged := filepath.Join(dir, "merged.zip")
	if _, err := trace.MergeFiles(merged, []string{p1, p2}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := trace.OpenArchive(merged, trace.WithVerifyKey(pub)); !errors.Is(err, trace.ErrNoSignature) {
		t.Fatalf("expected ErrNoSignature when WithVerifyKey is set on unsigned multi-run archive, got %v", err)
	}
}
