package trace_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestWhatIfReplaySubstitutionAndImmutability(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	if err := rec.World().WriteFile("a.txt", []byte("init"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("init")

	if _, _, err := rec.RecordEffect("model", "p1", func() ([]byte, error) { return []byte("first"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("a.txt", []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s1")

	if _, _, err := rec.RecordEffect("model", "p2", func() ([]byte, error) { return []byte("second"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("b.txt", []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s2")

	bundlePath := filepath.Join(t.TempDir(), "run.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	replayStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, replayStore)
	if err != nil {
		t.Fatal(err)
	}

	substVal := []byte("alt-second")
	rr, err := trace.ReplayWithSubstitution(replayStore, &bundle, &trace.Substitution{
		Seq:   1,
		Value: substVal,
	})
	if err != nil {
		t.Fatalf("ReplayWithSubstitution: %v", err)
	}

	// Mutating caller's slice after init must not affect replay or original bundle.
	substVal[0] = 'X'

	// Original bundle must remain untouched in memory.
	if string(bundle.Recording.Effects[1].Value) != "second" {
		t.Fatalf("original bundle mutated: got %q, want %q", bundle.Recording.Effects[1].Value, "second")
	}

	// Step 1 (before substituted effect) must still match.
	v1, err := rr.ReplayEffect("model", "p1")
	if err != nil || string(v1) != "first" {
		t.Fatalf("effect 0 = (%q, %v), want (%q, nil)", v1, err, "first")
	}
	if err := rr.World().WriteFile("a.txt", v1, 0o644); err != nil {
		t.Fatal(err)
	}
	if chk, err := rr.Step("s1"); err != nil || !chk.Match {
		t.Fatalf("step 1 = (%+v, %v), want match", chk, err)
	}

	// Effect 1 returns the substituted value.
	v2, err := rr.ReplayEffect("model", "p2")
	if err != nil || string(v2) != "alt-second" {
		t.Fatalf("effect 1 = (%q, %v), want (%q, nil)", v2, err, "alt-second")
	}
	if err := rr.World().WriteFile("b.txt", v2, 0o644); err != nil {
		t.Fatal(err)
	}

	// Step 2 diverges with world-mismatch.
	_, err = rr.Step("s2")
	wantDivergence(t, err, journal.ClassWorldMismatch, 2)

	// Pure replay (PR-1): requesting an unrecorded effect after substitution reports exhausted.
	_, err = rr.ReplayEffect("model", "p3-unrecorded")
	wantDivergence(t, err, journal.ClassExhausted, 3)
}

func TestWhatIfReplayDropsStreamingChunks(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")

	if _, _, err := rec.RecordEffectChunks("model", "stream", func() ([]byte, []int, error) {
		return []byte("hello world"), []int{5, 6}, nil
	}); err != nil {
		t.Fatal(err)
	}
	rec.Step("done")

	bundlePath := filepath.Join(t.TempDir(), "stream.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	replayStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, replayStore)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Recording.Effects[0].Chunks) != 2 {
		t.Fatalf("expected 2 recorded chunks, got %v", bundle.Recording.Effects[0].Chunks)
	}

	rr, err := trace.ReplayWithSubstitution(replayStore, &bundle, &trace.Substitution{
		Seq:   0,
		Value: []byte("short"),
	})
	if err != nil {
		t.Fatalf("ReplayWithSubstitution: %v", err)
	}

	val, chunks, err := rr.ReplayEffectChunks("model", "stream")
	if err != nil {
		t.Fatalf("ReplayEffectChunks: %v", err)
	}
	if string(val) != "short" {
		t.Fatalf("value = %q, want %q", val, "short")
	}
	if len(chunks) != 0 {
		t.Fatalf("expected streaming chunks to be dropped on substitution, got %v", chunks)
	}
	// Original bundle's chunks must remain intact.
	if len(bundle.Recording.Effects[0].Chunks) != 2 {
		t.Fatalf("original bundle chunks mutated: %v", bundle.Recording.Effects[0].Chunks)
	}
}

func TestWhatIfReplaySubstitutesCASEffect(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")

	large := bytes.Repeat([]byte("A"), 40*1024)
	if _, _, err := rec.RecordEffectChunks("model", "big", func() ([]byte, []int, error) {
		return large, []int{20 * 1024, 20 * 1024}, nil
	}); err != nil {
		t.Fatal(err)
	}
	rec.Step("done")

	bundlePath := filepath.Join(t.TempDir(), "cas.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording(), trace.WithSpillThreshold(1024)); err != nil {
		t.Fatal(err)
	}

	replayStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, replayStore)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Recording.Effects[0].ValueRef == "" {
		t.Fatal("expected large effect to spill to CAS (ValueRef empty)")
	}

	rr, err := trace.ReplayWithSubstitution(replayStore, &bundle, &trace.Substitution{
		Seq:   0,
		Value: []byte("tiny-override"),
	})
	if err != nil {
		t.Fatalf("ReplayWithSubstitution: %v", err)
	}

	val, chunks, err := rr.ReplayEffectChunks("model", "big")
	if err != nil {
		t.Fatalf("ReplayEffectChunks: %v", err)
	}
	if string(val) != "tiny-override" {
		t.Fatalf("value = %q, want %q", val, "tiny-override")
	}
	if len(chunks) != 0 {
		t.Fatalf("expected chunks dropped, got %v", chunks)
	}
	// Original CAS reference must remain intact in bundle.
	if bundle.Recording.Effects[0].ValueRef == "" {
		t.Fatal("original bundle ValueRef was cleared")
	}
}

func TestWhatIfReplayInvalidSeqFailsClosed(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, _, err := rec.RecordEffect("model", "k", func() ([]byte, error) { return []byte("v"), nil }); err != nil {
		t.Fatal(err)
	}
	rec.Step("s1")

	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}

	for _, seq := range []int{-1, 1, 99} {
		_, err := trace.ReplayWithSubstitution(store, &bundle, &trace.Substitution{
			Seq:   seq,
			Value: []byte("x"),
		})
		if err == nil {
			t.Fatalf("expected error for invalid seq %d, got nil", seq)
		}
		var div *journal.DivergenceError
		if errors.As(err, &div) {
			t.Fatalf("expected setup error, not DivergenceError: %v", err)
		}
	}
}
