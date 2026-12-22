package trace_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

// TestScale_10kSteps100kEffects_NFR2_2 verifies SRS NFR-2.2: runs of 10,000 steps
// and 100,000 effects record, replay completely, and detect divergence accurately.
func TestScale_10kSteps100kEffects_NFR2_2(t *testing.T) {
	const (
		numSteps        = 10_000
		effectsPerStep  = 10
		expectedEffects = numSteps * effectsPerStep
	)

	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	payload := []byte("ok")
	for step := 0; step < numSteps; step++ {
		for e := 0; e < effectsPerStep; e++ {
			if _, err := rec.Recorder().Record("model", "k", func() ([]byte, error) { return payload, nil }); err != nil {
				t.Fatalf("record step=%d effect=%d: %v", step, e, err)
			}
		}
		rec.Step("s")
	}

	recording := rec.Recording()
	if len(recording.Steps) != numSteps+1 {
		t.Fatalf("steps = %d, want %d", len(recording.Steps), numSteps+1)
	}
	if len(recording.Effects) != expectedEffects {
		t.Fatalf("effects = %d, want %d", len(recording.Effects), expectedEffects)
	}

	b := &trace.Bundle{Recording: recording, Store: s}
	rep, err := trace.Replay(s, b)
	if err != nil {
		t.Fatalf("Replay init failed: %v", err)
	}
	for step := 0; step < numSteps; step++ {
		for e := 0; e < effectsPerStep; e++ {
			val, err := rep.ReplayEffect("model", "k")
			if err != nil {
				t.Fatalf("ReplayEffect step=%d effect=%d: %v", step, e, err)
			}
			if string(val) != "ok" {
				t.Fatalf("unexpected replayed value: %q", val)
			}
		}
		chk, err := rep.Step("s")
		if err != nil || !chk.Match {
			t.Fatalf("Step %d failed: chk=%+v err=%v", step, chk, err)
		}
	}
	if err := rep.CheckComplete(); err != nil {
		t.Fatalf("CheckComplete failed: %v", err)
	}

	// Negative check: divergence at step 0 with wrong effect key must be classified accurately.
	repDiv, err := trace.Replay(s, b)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repDiv.ReplayEffect("model", fmt.Sprintf("wrong-%d", numSteps))
	var divErr *journal.DivergenceError
	if !errors.As(err, &divErr) || divErr.Class != journal.ClassEffectMismatch {
		t.Fatalf("expected ClassEffectMismatch, got %v", err)
	}
}
