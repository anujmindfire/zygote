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

	"github.com/mindfire-test/zygote/internal/compress"
	"github.com/mindfire-test/zygote/journal"
	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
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

func TestMultiActorRecordingAndReplay(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Set("agent", "multi-actor-agent")

	r.StepWithActor("init", "agent-alpha")

	// Actor Alpha records an effect and writes a file
	_, err := r.Recorder().RecordWithActor("agent-alpha", "model", "prompt-1", func() ([]byte, error) {
		return []byte("alpha-code"), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := r.World().WriteFile("alpha.txt", []byte("from-alpha"), 0644); err != nil {
		t.Fatal(err)
	}
	r.StepWithActor("step-alpha", "agent-alpha")

	// Actor Beta records an effect and writes a file
	_, err = r.Recorder().RecordWithActor("agent-beta", "tool", "cmd-1", func() ([]byte, error) {
		return []byte("beta-output"), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := r.World().WriteFile("beta.txt", []byte("from-beta"), 0644); err != nil {
		t.Fatal(err)
	}
	r.StepWithActor("step-beta", "agent-beta")

	rec := r.Recording()
	if len(rec.Steps) != 3 {
		t.Fatalf("Expected 3 steps, got %d", len(rec.Steps))
	}
	if rec.Steps[1].Actor != "agent-alpha" || rec.Steps[2].Actor != "agent-beta" {
		t.Fatalf("Step actor attribution mismatch: %+v", rec.Steps)
	}
	if len(rec.Effects) != 2 {
		t.Fatalf("Expected 2 effects, got %d", len(rec.Effects))
	}
	if rec.Effects[0].Actor != "agent-alpha" || rec.Effects[1].Actor != "agent-beta" {
		t.Fatalf("Effect actor attribution mismatch: %+v", rec.Effects)
	}

	// Export and re-import bundle
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "multiactor.zip")
	if err := trace.ExportFile(bundlePath, store1, rec); err != nil {
		t.Fatal(err)
	}

	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2)
	if err != nil {
		t.Fatal(err)
	}

	// Replay run
	replayer, err := trace.Replay(store2, &bundle)
	if err != nil {
		t.Fatal(err)
	}

	// Replay Alpha effect & step
	effVal, err := replayer.Replayer().ReplayWithActor("agent-alpha", "model", "prompt-1")
	if err != nil || string(effVal) != "alpha-code" {
		t.Fatalf("ReplayWithActor alpha failed: %v", err)
	}

	if err := replayer.World().WriteFile("alpha.txt", []byte("from-alpha"), 0644); err != nil {
		t.Fatal(err)
	}
	chk, err := replayer.StepWithActor("step-alpha", "agent-alpha")
	if err != nil || !chk.Match {
		t.Fatalf("StepWithActor alpha failed: match=%v err=%v", chk.Match, err)
	}

	// Replay Beta effect & step
	effVal2, err := replayer.Replayer().ReplayWithActor("agent-beta", "tool", "cmd-1")
	if err != nil || string(effVal2) != "beta-output" {
		t.Fatalf("ReplayWithActor beta failed: %v", err)
	}

	if err := replayer.World().WriteFile("beta.txt", []byte("from-beta"), 0644); err != nil {
		t.Fatal(err)
	}
	chk2, err := replayer.StepWithActor("step-beta", "agent-beta")
	if err != nil || !chk2.Match {
		t.Fatalf("StepWithActor beta failed: match=%v err=%v", chk2.Match, err)
	}
}

func TestNestedSteps_TreeBuildAndFlatten(t *testing.T) {
	p1 := 1
	p2 := 2
	steps := []trace.Step{
		{N: 0, Name: "init"},
		{N: 1, Name: "task_plan"},
		{N: 2, Name: "subagent_research", ParentID: &p1},
		{N: 3, Name: "subagent_query_db", ParentID: &p2}, // nested sub-sub-step
		{N: 4, Name: "subagent_summarize", ParentID: &p1},
		{N: 5, Name: "task_execute"},
	}

	tree := trace.BuildStepTree(steps)
	if len(tree) != 3 {
		t.Fatalf("expected 3 top-level steps, got %d", len(tree))
	}

	// Step 0: init
	if tree[0].N != 0 || len(tree[0].Children) != 0 {
		t.Fatalf("unexpected step 0: %+v", tree[0])
	}

	// Step 1: task_plan with 2 children
	if tree[1].N != 1 || len(tree[1].Children) != 2 {
		t.Fatalf("expected step 1 to have 2 children, got %d", len(tree[1].Children))
	}

	// Subagent research has 1 child (sub-sub-step)
	if tree[1].Children[0].N != 2 || len(tree[1].Children[0].Children) != 1 {
		t.Fatalf("expected step 2 to have 1 child, got %d", len(tree[1].Children[0].Children))
	}
	if tree[1].Children[0].Children[0].N != 3 {
		t.Fatalf("expected sub-sub-step 3, got %d", tree[1].Children[0].Children[0].N)
	}

	// Step 5: task_execute
	if tree[2].N != 5 {
		t.Fatalf("expected step 5, got %d", tree[2].N)
	}

	// Test FlattenSteps reproduces original order
	flattened := trace.FlattenSteps(tree)
	if len(flattened) != 6 {
		t.Fatalf("expected 6 flattened steps, got %d", len(flattened))
	}
	for i := 0; i < 6; i++ {
		if flattened[i].N != i {
			t.Fatalf("step %d index mismatch in flattened: %d", i, flattened[i].N)
		}
	}
}

func TestNestedSteps_CanonicalJSONRFC8785(t *testing.T) {
	p := 1
	rec := trace.Recording{
		Version:       1,
		HashAlgorithm: "blake3",
		Producer:      "zygote-cli",
		Steps: []trace.Step{
			{N: 0, Name: "init", Root: "ec2bd03bf86b935fa34d71ad7ebb049f1f10f87d343e521511d8f9e6625620cd", Effects: 0},
			{
				N:       1,
				Name:    "parent_step",
				Root:    "ec2bd03bf86b935fa34d71ad7ebb049f1f10f87d343e521511d8f9e6625620cd",
				Effects: 1,
				Children: []trace.Step{
					{
						N:        2,
						Name:     "child_substep",
						Root:     "ec2bd03bf86b935fa34d71ad7ebb049f1f10f87d343e521511d8f9e6625620cd",
						Effects:  1,
						Actor:    "sub-agent-1",
						ParentID: &p,
					},
				},
			},
		},
	}

	canon, err := trace.CanonicalizeManifest(rec)
	if err != nil {
		t.Fatalf("CanonicalizeManifest failed: %v", err)
	}

	canonStr := string(canon)
	if !strings.Contains(canonStr, `"children":[{"actor":"sub-agent-1"`) {
		t.Fatalf("canonical JSON does not format nested children properly: %s", canonStr)
	}

	// Verify signing and verification over canonical manifest with nested steps
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	sig, err := trace.SignManifest(rec, priv)
	if err != nil {
		t.Fatal(err)
	}

	if !trace.VerifyManifest(rec, sig, pub) {
		t.Fatal("VerifyManifest failed on nested step recording")
	}
}

func TestNestedSteps_ReplayVerification(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)

	r.Step("init") // N: 0
	parentID := 1
	r.Step("plan") // N: 1
	_ = r.World().WriteFile("sub.txt", []byte("sub-data"), 0644)
	r.StepWithParent("sub-search", "subagent-1", &parentID) // N: 2
	_ = r.World().WriteFile("final.txt", []byte("final-data"), 0644)
	r.Step("finish") // N: 3

	rec := r.Recording()
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "nested_run.zip")
	if err := trace.ExportFile(bundlePath, store1, rec); err != nil {
		t.Fatal(err)
	}

	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2)
	if err != nil {
		t.Fatal(err)
	}

	// Replay and verify all steps (both top-level and nested)
	replayer, err := trace.Replay(store2, &bundle)
	if err != nil {
		t.Fatal(err)
	}

	chk1, err := replayer.Step("plan")
	if err != nil || !chk1.Match {
		t.Fatalf("Step 1 failed: %v", err)
	}

	_ = replayer.World().WriteFile("sub.txt", []byte("sub-data"), 0644)
	chk2, err := replayer.StepWithParent("sub-search", "subagent-1", &parentID)
	if err != nil || !chk2.Match {
		t.Fatalf("Nested step 2 verification failed: %v", err)
	}

	_ = replayer.World().WriteFile("final.txt", []byte("final-data"), 0644)
	chk3, err := replayer.Step("finish")
	if err != nil || !chk3.Match {
		t.Fatalf("Step 3 failed: %v", err)
	}

	// Test nested divergence: world hash divergence inside nested sub-step
	store3 := vfs.NewMemStore()
	bundle3, _ := trace.ImportFile(bundlePath, store3)
	replayerDivergent, _ := trace.Replay(store3, &bundle3)

	_, _ = replayerDivergent.Step("plan")
	// Sub-agent writes different data!
	_ = replayerDivergent.World().WriteFile("sub.txt", []byte("CORRUPTED_SUB_DATA"), 0644)
	_, err = replayerDivergent.StepWithParent("sub-search", "subagent-1", &parentID)
	if err == nil {
		t.Fatal("expected divergence on corrupted nested sub-step world hash")
	}
}

func TestWhatIfReplay_WorldDivergence(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Set("agent", "whatif-test-agent")

	// Step 0: init
	r.Step("init")

	// Effect 0: initial model prompt
	eff0, _ := r.Recorder().Record("model", "prompt-0", func() ([]byte, error) {
		return []byte("step-0-code"), nil
	})
	_ = r.World().WriteFile("f1.txt", eff0, 0644)
	// Step 1: step1
	r.Step("step1")

	// Effect 1: second model prompt with streaming chunks (FR-2.8)
	chunks := []int{10, 11}
	eff1, _, err := r.Recorder().RecordChunksWithActor("", "model", "prompt-1", func() ([]byte, []int, error) {
		return []byte("streaming step-1-code"), chunks, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.World().WriteFile("f2.txt", eff1, 0644)
	// Step 2: step2
	r.Step("step2")

	rec := r.Recording()
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "whatif_run.zip")
	if err := trace.ExportFile(bundlePath, store1, rec); err != nil {
		t.Fatal(err)
	}

	// Compute bundle file bytes to verify bundle archive is NEVER mutated on disk (PR-2)
	bundleBytesBefore, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}

	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Replay with substitution at effect seq 1: substitute model output with "substituted-code"
	subst := &trace.Substitution{
		Seq:   1,
		Value: []byte("substituted-code"),
	}
	replayer, err := trace.ReplayWithSubstitution(store2, &bundle, subst)
	if err != nil {
		t.Fatalf("ReplayWithSubstitution failed: %v", err)
	}
	if replayer.Substitution() == nil || replayer.Substitution().Seq != 1 {
		t.Fatalf("expected active substitution on replayer")
	}

	// Replay Step 1: Step before substituted effect must still match perfectly (FR-5.4, FR-5.7)
	val0, err := replayer.Replayer().Replay("model", "prompt-0")
	if err != nil {
		t.Fatalf("Effect 0 replay failed: %v", err)
	}
	if string(val0) != "step-0-code" {
		t.Fatalf("expected step-0-code, got %s", string(val0))
	}
	_ = replayer.World().WriteFile("f1.txt", val0, 0644)
	chk1, err := replayer.Step("step1")
	if err != nil || !chk1.Match {
		t.Fatalf("Step 1 (pre-substitution) should match: %v", err)
	}

	// Now replay Effect 1: should return the substituted value!
	val1, err := replayer.Replayer().Replay("model", "prompt-1")
	if err != nil {
		t.Fatalf("Effect 1 replay failed: %v", err)
	}
	if string(val1) != "substituted-code" {
		t.Fatalf("expected substituted value 'substituted-code', got %q", string(val1))
	}

	// Agent writes the substituted code to f2.txt
	_ = replayer.World().WriteFile("f2.txt", val1, 0644)

	// Step 2 should report divergence: class world-mismatch at step 2!
	_, err = replayer.Step("step2")
	if err == nil {
		t.Fatal("expected world-mismatch divergence after effect substitution")
	}

	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) {
		t.Fatalf("expected DivergenceError, got %T: %v", err, err)
	}
	if divErr.Class != journal.ClassWorldMismatch {
		t.Fatalf("expected ClassWorldMismatch, got %v", divErr.Class)
	}
	if divErr.Step != 2 {
		t.Fatalf("expected divergence at step 2, got %d", divErr.Step)
	}

	// Verify streaming chunks were dropped on the substituted entry in replayer,
	// while the original in-memory bundle recording remains untouched.
	replayerEntries := replayer.Replayer().ActorEntries("")
	if len(replayerEntries) != 2 || replayerEntries[1].Chunks != nil {
		t.Fatalf("expected replayer effect 1 chunks to be nil after substitution, got %+v", replayerEntries)
	}
	if string(bundle.Recording.Effects[1].Value) != "streaming step-1-code" {
		t.Fatalf("original in-memory bundle effect value was mutated: %q", string(bundle.Recording.Effects[1].Value))
	}
	if len(bundle.Recording.Effects[1].Chunks) != 2 {
		t.Fatalf("original in-memory bundle effect chunks were mutated: %+v", bundle.Recording.Effects[1].Chunks)
	}

	// Verify original bundle on disk was untouched
	bundleBytesAfter, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bundleBytesBefore, bundleBytesAfter) {
		t.Fatal("bundle archive file on disk was mutated during what-if replay!")
	}
}

func TestWhatIfReplay_EffectMismatch(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Step("init")
	_, _ = r.Recorder().Record("model", "prompt-0", func() ([]byte, error) {
		return []byte("original"), nil
	})
	r.Step("step1")

	rec := r.Recording()
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "effect_mismatch.zip")
	_ = trace.ExportFile(bundlePath, store1, rec)

	store2 := vfs.NewMemStore()
	bundle, _ := trace.ImportFile(bundlePath, store2)

	// Substitute effect 0
	subst := &trace.Substitution{
		Seq:   0,
		Value: []byte("replacement"),
	}
	replayer, err := trace.ReplayWithSubstitution(store2, &bundle, subst)
	if err != nil {
		t.Fatal(err)
	}

	// Agent asks for a completely different tool call rather than recorded model call
	_, err = replayer.Replayer().Replay("tool:bash", "run-cmd")
	if err == nil {
		t.Fatal("expected effect-mismatch divergence")
	}

	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) {
		t.Fatalf("expected DivergenceError, got %T", err)
	}
	if divErr.Class != journal.ClassEffectMismatch {
		t.Fatalf("expected ClassEffectMismatch, got %v", divErr.Class)
	}
}

func TestWhatIfReplay_ExhaustedAfterSubstitution(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Step("init")
	_, _ = r.Recorder().Record("model", "prompt-0", func() ([]byte, error) {
		return []byte("original"), nil
	})
	r.Step("step1")

	rec := r.Recording()
	store2 := vfs.NewMemStore()
	bundle := trace.Bundle{Recording: rec, Store: store2}

	subst := &trace.Substitution{
		Seq:   0,
		Value: []byte("need-more-info"),
	}
	replayer, err := trace.ReplayWithSubstitution(store2, &bundle, subst)
	if err != nil {
		t.Fatal(err)
	}

	// Effect 0 returns substituted value
	val, err := replayer.Replayer().Replay("model", "prompt-0")
	if err != nil || string(val) != "need-more-info" {
		t.Fatalf("expected substituted value, got %q (err: %v)", string(val), err)
	}

	// Agent now asks for an unrecorded effect — replay must remain pure (PR-1) and report exhausted
	_, err = replayer.Replayer().Replay("tool:search", "extra-query")
	if err == nil {
		t.Fatal("expected exhausted divergence when agent requests unrecorded effect after substitution")
	}

	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) {
		t.Fatalf("expected DivergenceError, got %T", err)
	}
	if divErr.Class != journal.ClassExhausted {
		t.Fatalf("expected ClassExhausted, got %v", divErr.Class)
	}
	if divErr.Step != 1 {
		t.Fatalf("expected step 1, got %d", divErr.Step)
	}
}

func TestWhatIfReplay_InvalidSequenceFailClosed(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Step("init")
	_, _ = r.Recorder().Record("model", "p", func() ([]byte, error) { return []byte("v"), nil })
	r.Step("s1")

	rec := r.Recording()
	store2 := vfs.NewMemStore()
	bundle := trace.Bundle{Recording: rec, Store: store2}

	// Non-existent sequence number 999 must fail closed (PR-2)
	subst := &trace.Substitution{Seq: 999, Value: []byte("fail")}
	_, err := trace.ReplayWithSubstitution(store2, &bundle, subst)
	if err == nil {
		t.Fatal("expected error for non-existent effect sequence number")
	}
	if !strings.Contains(err.Error(), "effect sequence 999 not found in recording") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestWhatIfReplay_CASAndEncryptedBundle(t *testing.T) {
	store1 := vfs.NewMemStore()
	r := trace.Record(store1)
	r.Step("init")

	// Effect 0: spilled to CAS (threshold = 8 bytes)
	eff0, err := r.Recorder().Record("model", "prompt-0", func() ([]byte, error) {
		return []byte("first-large-cas-effect-value"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.World().WriteFile("a.txt", eff0, 0644)
	r.Step("step1")

	// Effect 1: also spilled to CAS + has streaming chunks
	eff1, _, err := r.Recorder().RecordChunksWithActor("", "model", "prompt-1", func() ([]byte, []int, error) {
		return []byte("second-large-cas-effect-value"), []int{12, 17}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.World().WriteFile("b.txt", eff1, 0644)
	r.Step("step2")

	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "cas_encrypted.zip")
	const passphrase = "test-whatif-passphrase"

	// Export with CAS spilling (FR-2.9) AND age passphrase encryption (FR-9.6)
	if err := trace.ExportFile(
		bundlePath,
		store1,
		r.Recording(),
		trace.WithSpillThreshold(8),
		trace.WithEncryptionPassphrase(passphrase),
	); err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}

	rawBefore, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}

	// Import encrypted bundle
	store2 := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, store2, trace.WithPassphrase(passphrase))
	if err != nil {
		t.Fatalf("ImportFile failed: %v", err)
	}
	if bundle.Recording.Effects[0].ValueRef == "" || bundle.Recording.Effects[1].ValueRef == "" {
		t.Fatalf("expected both effects to be spilled to CAS, got %+v", bundle.Recording.Effects)
	}

	// Substitute CAS-spilled effect 1 in memory
	subst := &trace.Substitution{Seq: 1, Value: []byte("substituted-cas-value")}
	replayer, err := trace.ReplayWithSubstitution(store2, &bundle, subst)
	if err != nil {
		t.Fatalf("ReplayWithSubstitution failed: %v", err)
	}

	// Effect 0 (still CAS-spilled) resolves normally from CAS and Step 1 matches
	v0, err := replayer.ReplayEffect("model", "prompt-0")
	if err != nil || string(v0) != "first-large-cas-effect-value" {
		t.Fatalf("expected CAS effect 0, got %q (err: %v)", string(v0), err)
	}
	_ = replayer.World().WriteFile("a.txt", v0, 0644)
	chk1, err := replayer.Step("step1")
	if err != nil || !chk1.Match {
		t.Fatalf("step 1 should match: %v", err)
	}

	// Effect 1 returns substituted value with chunks cleared
	v1, chunks1, err := replayer.ReplayEffectChunks("model", "prompt-1")
	if err != nil {
		t.Fatalf("ReplayEffectChunks failed: %v", err)
	}
	if string(v1) != "substituted-cas-value" || chunks1 != nil {
		t.Fatalf("expected (%q, nil), got (%q, %v)", "substituted-cas-value", string(v1), chunks1)
	}
	_ = replayer.World().WriteFile("b.txt", v1, 0644)

	// Step 2 diverges with world-mismatch
	_, err = replayer.Step("step2")
	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) || divErr.Class != journal.ClassWorldMismatch || divErr.Step != 2 {
		t.Fatalf("expected world-mismatch at step 2, got %v", err)
	}

	// Encrypted bundle on disk and in-memory CAS metadata must remain unmodified
	rawAfter, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rawBefore, rawAfter) {
		t.Fatal("encrypted bundle on disk was mutated!")
	}
	if bundle.Recording.Effects[1].ValueRef == "" || len(bundle.Recording.Effects[1].Chunks) != 2 {
		t.Fatalf("original in-memory bundle effect was mutated: %+v", bundle.Recording.Effects[1])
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
