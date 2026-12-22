package trace_test

import (
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestContinueFromStepReplaysPrefixThenRecordsLive(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	if err := rec.World().WriteFile("a.txt", []byte("v0"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("init")

	if _, _, err := rec.RecordEffect("model", "p1", func() ([]byte, error) { return []byte("recorded-1"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("a.txt", []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s1")

	if _, _, err := rec.RecordEffect("model", "p2", func() ([]byte, error) { return []byte("recorded-2"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("a.txt", []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s2")

	origPath := filepath.Join(t.TempDir(), "orig.zip")
	if err := trace.ExportFile(origPath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	contStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(origPath, contStore)
	if err != nil {
		t.Fatal(err)
	}

	cont, err := trace.ContinueFromStep(contStore, &bundle, 1, "orig.zip")
	if err != nil {
		t.Fatalf("ContinueFromStep: %v", err)
	}
	if cont.IsLive() {
		t.Fatal("expected replay mode before step 1")
	}

	// Before step 1: effect is replayed purely; liveFn must NOT be invoked.
	liveCalled := false
	v1, err := cont.Effect("model", "p1", func() ([]byte, error) {
		liveCalled = true
		return []byte("should-not-run"), nil
	})
	if err != nil || string(v1) != "recorded-1" || liveCalled {
		t.Fatalf("replayed effect 0 = (%q, %v, liveCalled=%v)", v1, err, liveCalled)
	}
	if err := cont.World().WriteFile("a.txt", []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if chk, err := cont.Step("s1"); err != nil || !chk.Match {
		t.Fatalf("step 1 = (%+v, %v)", chk, err)
	}
	if !cont.IsLive() {
		t.Fatal("expected live mode immediately after step 1")
	}

	// After step 1: effects execute live and are recorded with new values/keys.
	vLive, err := cont.Effect("model", "live-prompt", func() ([]byte, error) {
		liveCalled = true
		return []byte("live-answer"), nil
	})
	if err != nil || string(vLive) != "live-answer" || !liveCalled {
		t.Fatalf("live effect = (%q, %v, liveCalled=%v)", vLive, err, liveCalled)
	}
	if err := cont.World().WriteFile("live.txt", vLive, 0o644); err != nil {
		t.Fatal(err)
	}
	if chk, err := cont.Step("live-step"); err != nil || !chk.Match {
		t.Fatalf("live step = (%+v, %v)", chk, err)
	}

	cont.Finish()
	newRec := cont.Recording()
	if newRec.Meta[trace.ContinuedFromBundleMetaKey] != "orig.zip" {
		t.Fatalf("continued_from_bundle = %q, want orig.zip", newRec.Meta[trace.ContinuedFromBundleMetaKey])
	}
	if newRec.Meta[trace.ContinuedFromStepMetaKey] != "1" {
		t.Fatalf("continued_from_step = %q, want 1", newRec.Meta[trace.ContinuedFromStepMetaKey])
	}
	if len(newRec.Steps) != 3 || newRec.Steps[2].Name != "live-step" {
		t.Fatalf("unexpected steps: %+v", newRec.Steps)
	}
	if len(newRec.Effects) != 2 || newRec.Effects[1].Key != "live-prompt" || string(newRec.Effects[1].Value) != "live-answer" {
		t.Fatalf("unexpected effects: %+v", newRec.Effects)
	}

	// Export and replay the continued bundle end-to-end to prove it is valid and self-contained.
	newPath := filepath.Join(t.TempDir(), "continued.zip")
	if err := trace.ExportFile(newPath, contStore, newRec); err != nil {
		t.Fatal(err)
	}
	verifyStore := vfs.NewMemStore()
	newBundle, err := trace.ImportFile(newPath, verifyStore)
	if err != nil {
		t.Fatalf("ImportFile continued bundle: %v", err)
	}
	rr, err := trace.Replay(verifyStore, &newBundle)
	if err != nil {
		t.Fatalf("Replay continued bundle: %v", err)
	}
	if _, err := rr.ReplayEffect("model", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := rr.World().WriteFile("a.txt", []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.Step("s1"); err != nil {
		t.Fatal(err)
	}
	gotLive, err := rr.ReplayEffect("model", "live-prompt")
	if err != nil || string(gotLive) != "live-answer" {
		t.Fatalf("replay live effect = (%q, %v)", gotLive, err)
	}
	if err := rr.World().WriteFile("live.txt", gotLive, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.Step("live-step"); err != nil {
		t.Fatal(err)
	}
	if err := rr.CheckComplete(); err != nil {
		t.Fatalf("CheckComplete: %v", err)
	}
}

func TestContinueFromStepAutoStepCarriesOver(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store, trace.WithAutoStep())
	rec.Step("init")
	if _, _, err := rec.RecordEffect("tool:read", "f1", func() ([]byte, error) { return []byte("c1"), nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rec.RecordEffect("tool:write", "f2", func() ([]byte, error) { return []byte("c2"), nil }); err != nil {
		t.Fatal(err)
	}
	rec.Finish()

	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}
	cont, err := trace.ContinueFromStep(store, &bundle, 1, "auto.zip")
	if err != nil {
		t.Fatal(err)
	}

	// Replaying tool:read closes step 1 automatically and transitions to live mode.
	if _, err := cont.Effect("tool:read", "f1", func() ([]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if !cont.IsLive() {
		t.Fatal("expected auto-step transition to live after step 1")
	}

	// Live tool effect should auto-derive step 2.
	if _, err := cont.Effect("tool:search", "q", func() ([]byte, error) { return []byte("res"), nil }); err != nil {
		t.Fatal(err)
	}
	cont.Finish()
	got := cont.Recording()
	if got.Meta["auto_step"] != "true" {
		t.Fatalf("expected auto_step=true carried over, got %+v", got.Meta)
	}
	if len(got.Steps) != 3 || got.Steps[2].Name != "auto:tool:search" {
		t.Fatalf("expected auto-derived live step 'auto:tool:search', got %+v", got.Steps)
	}
}

func TestContinueFromStepDivergenceBeforeKAndValidation(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, _, err := rec.RecordEffect("model", "k1", func() ([]byte, error) { return []byte("v1"), nil }); err != nil {
		t.Fatal(err)
	}
	rec.Step("s1")
	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}

	// Out-of-range K fails closed.
	for _, k := range []int{-1, 2, 10} {
		if _, err := trace.ContinueFromStep(store, &bundle, k, "orig.zip"); err == nil {
			t.Fatalf("expected error for invalid K=%d", k)
		}
	}

	// K == 0 enters live immediately.
	c0, err := trace.ContinueFromStep(store, &bundle, 0, "orig.zip")
	if err != nil || !c0.IsLive() {
		t.Fatalf("K=0: err=%v live=%v", err, c0 != nil && c0.IsLive())
	}

	// Divergence before K stops run and never enters live mode.
	c1, err := trace.ContinueFromStep(store, &bundle, 1, "orig.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c1.Effect("model", "wrong-key", func() ([]byte, error) { return []byte("x"), nil })
	wantDivergence(t, err, journal.ClassEffectMismatch, 1)
	if c1.IsLive() {
		t.Fatal("must not enter live mode after divergence before K")
	}
	wantDivergence(t, c1.CheckReached(), journal.ClassStepMismatch, 1)
}

func TestRunRecorderLastStepAndLiveChunks(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	if _, ok := rec.LastStep(); ok {
		t.Fatal("expected LastStep to return false on empty recorder")
	}
	rec.Step("init")
	last, ok := rec.LastStep()
	if !ok || last.N != 0 || last.Name != "init" {
		t.Fatalf("LastStep = (%+v, %v), want step 0 init", last, ok)
	}

	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}
	cont, err := trace.ContinueFromStep(store, &bundle, 0, "orig.zip")
	if err != nil {
		t.Fatal(err)
	}
	val, chunks, err := cont.EffectChunks("model", "stream-1", func() ([]byte, []int, error) {
		return []byte("hello world"), []int{5, 6}, nil
	})
	if err != nil {
		t.Fatalf("EffectChunks live failed: %v", err)
	}
	if string(val) != "hello world" || len(chunks) != 2 || chunks[0] != 5 || chunks[1] != 6 {
		t.Fatalf("EffectChunks = (%q, %v), want (%q, [5 6])", string(val), chunks, "hello world")
	}
}
