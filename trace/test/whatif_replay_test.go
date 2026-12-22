package trace_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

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
