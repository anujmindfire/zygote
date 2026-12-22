package trace_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestRunInputRecordAndReplayNeverInvokesLoader(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)

	loaded := false
	if err := rec.Input("checkout", func(w *vfs.World) error {
		loaded = true
		return w.WriteFile("README.md", []byte("hello input"), 0o644)
	}); err != nil {
		t.Fatalf("Input record: %v", err)
	}
	if !loaded {
		t.Fatal("expected loader to run during recording")
	}

	if _, _, err := rec.RecordEffect("model", "plan", func() ([]byte, error) { return []byte("ok"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("PLAN.md", []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("plan")

	bundlePath := filepath.Join(t.TempDir(), "input.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	replayStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, replayStore)
	if err != nil {
		t.Fatal(err)
	}
	rr, err := trace.Replay(replayStore, &bundle)
	if err != nil {
		t.Fatal(err)
	}

	// FR-3.3: On replay, the input's loader must NEVER be invoked.
	replayLoaderCalled := false
	chk, err := rr.Input("checkout", func(_ *vfs.World) error {
		replayLoaderCalled = true
		return nil
	})
	if err != nil || !chk.Match {
		t.Fatalf("Input replay = (%+v, %v), want match", chk, err)
	}
	if replayLoaderCalled {
		t.Fatal("input loader was invoked during replay (violates FR-3.3)")
	}

	got, err := rr.World().ReadFile("README.md")
	if err != nil || string(got) != "hello input" {
		t.Fatalf("ReadFile after Input replay = (%q, %v), want (hello input, nil)", got, err)
	}

	if _, err := rr.ReplayEffect("model", "plan"); err != nil {
		t.Fatal(err)
	}
	if err := rr.World().WriteFile("PLAN.md", []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.Step("plan"); err != nil {
		t.Fatal(err)
	}
	if err := rr.CheckComplete(); err != nil {
		t.Fatalf("CheckComplete: %v", err)
	}
}

func TestRunInputRejectsMissingObjects(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if err := rec.Input("dataset", func(w *vfs.World) error {
		return w.WriteFile("data.csv", []byte("a,b\n1,2\n"), 0o644)
	}); err != nil {
		t.Fatal(err)
	}

	// Build a bundle with an empty store (missing input objects) -> FR-3.4 must reject.
	emptyStore := vfs.NewMemStore()
	bundle := trace.Bundle{Recording: rec.Recording(), Store: emptyStore}
	rr, err := trace.Replay(emptyStore, &bundle)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rr.Input("dataset", nil)
	wantDivergence(t, err, journal.ClassMissingObject, 1)
}

func TestRunRecorderRewindTruncatesTimelineAndResetsWorld(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	if err := rec.World().WriteFile("f.txt", []byte("v0"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("init")

	if _, _, err := rec.RecordEffect("model", "e0", func() ([]byte, error) { return []byte("r0"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("f.txt", []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s1")

	if _, _, err := rec.RecordEffect("model", "e1", func() ([]byte, error) { return []byte("r1"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("f.txt", []byte("v2-bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s2-bad")

	// Out-of-range rewind fails closed.
	if err := rec.Rewind(-1); err == nil {
		t.Fatal("expected error for Rewind(-1)")
	}
	if err := rec.Rewind(99); err == nil {
		t.Fatal("expected error for Rewind(99)")
	}

	// Rewind to step 1: truncates s2-bad and e1, resets world to v1.
	if err := rec.Rewind(1); err != nil {
		t.Fatalf("Rewind(1): %v", err)
	}
	got, err := rec.World().ReadFile("f.txt")
	if err != nil || !bytes.Equal(got, []byte("v1")) {
		t.Fatalf("world after rewind = (%q, %v), want v1", got, err)
	}

	// Continue from step 1 with a new step s2-good.
	if _, _, err := rec.RecordEffect("model", "e1-good", func() ([]byte, error) { return []byte("r1-good"), nil }); err != nil {
		t.Fatal(err)
	}
	if err := rec.World().WriteFile("f.txt", []byte("v2-good"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("s2-good")

	final := rec.Recording()
	if len(final.Steps) != 3 || final.Steps[2].Name != "s2-good" || final.Steps[2].N != 2 {
		t.Fatalf("unexpected steps after rewind: %+v", final.Steps)
	}
	if len(final.Effects) != 2 || final.Effects[1].Key != "e1-good" || final.Effects[1].Seq != 1 {
		t.Fatalf("unexpected effects after rewind: %+v", final.Effects)
	}
}
