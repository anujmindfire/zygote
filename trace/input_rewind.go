package trace

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/mindfire-test/zygote/journal"
	"github.com/mindfire-test/zygote/vfs"
)

// Input loads external input state into the world via loader and captures it as a
// named input step (SRS FR-3.2). On replay, the loader is never invoked; instead the
// recorded world snapshot is verified and restored from the bundle (FR-3.3, FR-3.4).
func (r *RunRecorder) Input(name string, loader func(w *vfs.World) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if loader != nil {
		if err := loader(r.world); err != nil {
			return err
		}
	}
	r.addStepWithParentLocked(name, "", nil, map[string]string{"kind": "input"})
	return nil
}

// Rewind truncates the recording timeline to the given step index and resets the live
// world and effect journal back to that step's exact state (SRS FR-3.6).
func (r *RunRecorder) Rewind(step int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if step < 0 || step >= len(r.steps) {
		return fmt.Errorf("rewind step %d out of range [0, %d]", step, len(r.steps)-1)
	}
	target := r.steps[step]
	hBytes, err := hex.DecodeString(target.Root)
	if err != nil || len(hBytes) != len(vfs.Hash{}) {
		return fmt.Errorf("invalid root hash at step %d", step)
	}
	var h vfs.Hash
	copy(h[:], hBytes)
	snap := vfs.Snapshot{Root: h}
	if err := vfs.Verify(context.Background(), r.store, snap); err != nil {
		return fmt.Errorf("verifying rewind step %d: %w", step, err)
	}
	r.world = vfs.Fork(r.store, snap)
	r.steps = r.steps[:step+1]
	r.stepBase = step + 1
	r.journal.Truncate(target.Effects)
	return nil
}

// Input restores a recorded input step during replay without ever invoking loader (FR-3.2, FR-3.3).
// Before restoring, all objects referenced by the input snapshot are verified present in the store (FR-3.4).
func (r *RunReplayer) Input(name string, _ func(w *vfs.World) error) (Check, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stepIdx >= len(r.allSteps) {
		// Allow matching step 0 when an agent calls Input("init", ...) as its very first action.
		if r.stepIdx == 1 && len(r.allSteps) > 0 && r.allSteps[0].Name == name {
			return r.restoreInputStep(0)
		}
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassExhausted,
			Message: "agent executed more steps than recorded",
			Step:    r.stepIdx,
		}
	}

	// If step 0 itself was recorded as the named input and replay hasn't consumed any effects yet,
	// verify and restore step 0 without advancing past step 1.
	if r.stepIdx == 1 && r.effects == 0 && r.allSteps[0].Name == name && r.allSteps[0].Metadata["kind"] == "input" {
		return r.restoreInputStep(0)
	}

	expectedStep := r.allSteps[r.stepIdx]
	if expectedStep.Name != name {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("expected %q, got %q", expectedStep.Name, name),
			Step:    r.stepIdx,
		}
	}

	chk, err := r.restoreInputStep(r.stepIdx)
	if err != nil {
		return chk, err
	}
	r.stepIdx++
	r.replayer.SetStep(r.stepIdx)
	return chk, nil
}

func (r *RunReplayer) restoreInputStep(idx int) (Check, error) {
	s := r.allSteps[idx]
	hBytes, err := hex.DecodeString(s.Root)
	if err != nil || len(hBytes) != len(vfs.Hash{}) {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassMissingObject,
			Message: fmt.Sprintf("invalid input snapshot hash at step %d", s.N),
			Step:    s.N,
		}
	}
	var h vfs.Hash
	copy(h[:], hBytes)
	snap := vfs.Snapshot{Root: h}
	if err := vfs.Verify(context.Background(), r.store, snap); err != nil {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassMissingObject,
			Message: fmt.Sprintf("input objects missing or corrupt at step %d: %v", s.N, err),
			Step:    s.N,
		}
	}
	r.world = vfs.Fork(r.store, snap)
	return Check{
		N:        s.N,
		Name:     s.Name,
		Expected: snap,
		Actual:   snap,
		Match:    true,
	}, nil
}
