package trace_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestBuildStepTree_HandlesCyclesWithoutPanic(t *testing.T) {
	p1, p2 := 1, 2
	steps := []trace.Step{
		{N: 1, Name: "a", ParentID: &p2},
		{N: 2, Name: "b", ParentID: &p1},
		{N: 3, Name: "self", ParentID: func() *int { x := 3; return &x }()},
	}
	tree := trace.BuildStepTree(steps)
	flat := trace.FlattenSteps(tree)
	if len(flat) != 3 {
		t.Fatalf("expected all 3 cyclic steps preserved without panic, got %d", len(flat))
	}
}

func TestCheckComplete_CountsDirectJournalReplayerCalls(t *testing.T) {
	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	if _, err := journal.ModelRecord(rec.Recorder(), "prompt", func() (string, error) { return "ans", nil }); err != nil {
		t.Fatal(err)
	}
	rec.Step("done")

	b := &trace.Bundle{Recording: rec.Recording(), Store: s}
	rep, err := trace.Replay(s, b)
	if err != nil {
		t.Fatal(err)
	}
	val, err := journal.ModelReplay(rep.Replayer(), "prompt")
	if err != nil || val != "ans" {
		t.Fatalf("ModelReplay = (%q, %v)", val, err)
	}
	if _, err := rep.Step("done"); err != nil {
		t.Fatal(err)
	}
	if err := rep.CheckComplete(); err != nil {
		t.Fatalf("CheckComplete must succeed when effects consumed via rep.Replayer(): %v", err)
	}
}

func TestReplay_ClassUninstrumentedWhenCodeUnchanged(t *testing.T) {
	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	if err := rec.World().WriteFile("out.txt", []byte("run-1"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("write")

	b := &trace.Bundle{Recording: rec.Recording(), Store: s}
	rep, err := trace.Replay(s, b)
	if err != nil {
		t.Fatal(err)
	}
	rep.SetCodeUnchanged(true)
	if err := rep.World().WriteFile("out.txt", []byte("run-2-nondet"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = rep.Step("write")
	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) {
		t.Fatalf("expected DivergenceError, got %v", err)
	}
	if divErr.Class != journal.ClassUninstrumented {
		t.Fatalf("expected ClassUninstrumented, got %s", divErr.Class)
	}
}

func TestRunRecorder_InputRollbackOnError(t *testing.T) {
	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	before := rec.World().Snapshot()

	err := rec.Input("bad-input", func(w *vfs.World) error {
		_ = w.WriteFile("partial.txt", []byte("should-rollback"), 0o644)
		// Calling a RunRecorder method inside loader must not deadlock.
		_ = rec.World().Snapshot()
		return errors.New("loader failed")
	})
	if err == nil {
		t.Fatal("expected loader error")
	}
	if rec.World().Snapshot() != before {
		t.Fatal("world was mutated despite loader error")
	}
}

func TestContinuationRunner_ConcurrentReadsAndPrefixRecording(t *testing.T) {
	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	rec.Step("s1")
	rec.Step("s2")
	b := &trace.Bundle{Recording: rec.Recording(), Store: s}

	runner, err := trace.ContinueFromStep(s, b, 2, "src.zip")
	if err != nil {
		t.Fatal(err)
	}
	// Before reaching step 2, Recording() must return only the replayed prefix (step 0).
	prefix := runner.Recording()
	if len(prefix.Steps) != 1 {
		t.Fatalf("expected 1 prefix step before step 1, got %d", len(prefix.Steps))
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = runner.IsLive()
			_ = runner.World()
			_ = runner.Recording()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = runner.Step("s1")
		_, _ = runner.Step("s2")
		_, _ = runner.Step("s3-live")
		runner.Finish()
	}()
	wg.Wait()
	if !runner.IsLive() {
		t.Fatal("expected runner to be in live mode after step 2")
	}
}
