package trace

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/mindfire/zygote/journal"
	"github.com/mindfire/zygote/vfs"
)

// RunRecorder orchestrates the agent's live filesystem (World) and its
// nondeterministic effects (Journal), allowing discrete Steps to be captured.
type RunRecorder struct {
	world    *vfs.World
	journal  *journal.Recorder
	steps    []Step
	meta     map[string]string
	stepBase int
	auto     bool
}

// Record begins a new trace tracking session on top of a store.
func Record(store vfs.Store, opts ...Option) *RunRecorder {
	r := &RunRecorder{
		world:   vfs.NewWorld(store),
		journal: journal.NewRecorder(),
		steps:   make([]Step, 0),
		meta:    make(map[string]string),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Set stores arbitrary string metadata for the run (e.g. model version, commit).
func (r *RunRecorder) Set(key, value string) {
	r.meta[key] = value
}

// World returns the live Virtual File System the agent is currently editing.
func (r *RunRecorder) World() *vfs.World {
	return r.world
}

// Recorder returns the journal for logging nondeterministic effects.
func (r *RunRecorder) Recorder() *journal.Recorder {
	return r.journal
}

// Step captures the current world state and effect count as a named boundary.
func (r *RunRecorder) Step(name string) {
	r.addStep(name, nil)
}

func (r *RunRecorder) addStep(name string, metadata map[string]string) *Step {
	snap := r.world.Snapshot()
	effs := len(r.journal.Entries())

	step := Step{
		N:        r.stepBase,
		Name:     name,
		Root:     hex.EncodeToString(snap.Root[:]),
		Effects:  effs,
		Metadata: metadata,
	}

	r.steps = append(r.steps, step)
	r.stepBase++
	return &step
}

// Recording returns the finalized manifest of all steps and effects.
func (r *RunRecorder) Recording() Recording {
	return Recording{
		Version:       1,
		HashAlgorithm: "blake3",
		Producer:      "zygote-cli",
		Meta:          r.meta,
		Steps:         r.steps,
		Effects:       r.journal.Entries(),
	}
}

// RunReplayer orchestrates the replay of a run, checking step boundaries against a Bundle.
type RunReplayer struct {
	store    vfs.Store
	bundle   *Bundle
	replayer *journal.Replayer
	world    *vfs.World
	stepIdx  int
	effects  int
	auto     bool
}

// Replay initializes a RunReplayer from a Bundle.
func Replay(store vfs.Store, bundle *Bundle) (*RunReplayer, error) {
	return ReplayWithSubstitution(store, bundle, nil)
}

// ReplayWithSubstitution initializes a RunReplayer from a Bundle with an optional
// single in-memory effect substitution (FR-5.7). The original bundle is never modified.
// If the substituted effect had streaming chunks (FR-2.8), they are dropped; if its
// original value was stored in CAS (FR-2.9), the reference is cleared in favor of the
// substituted in-memory bytes.
func ReplayWithSubstitution(store vfs.Store, bundle *Bundle, subst *Substitution) (*RunReplayer, error) {
	if len(bundle.Recording.Steps) == 0 {
		return nil, fmt.Errorf("bundle has no steps")
	}

	effects := bundle.Recording.Effects
	if subst != nil {
		if subst.Seq < 0 {
			return nil, fmt.Errorf("invalid effect sequence %d", subst.Seq)
		}
		cloned := make([]journal.Entry, len(effects))
		found := false
		for i, e := range effects {
			e.Value = append([]byte(nil), e.Value...)
			e.Chunks = append([]int(nil), e.Chunks...)
			if e.Seq == subst.Seq {
				if subst.Value == nil {
					e.Value = []byte{}
				} else {
					e.Value = append([]byte(nil), subst.Value...)
				}
				e.ValueRef = ""
				e.ValueSize = 0
				e.Chunks = nil
				found = true
			}
			cloned[i] = e
		}
		if !found {
			return nil, fmt.Errorf("effect sequence %d not found in recording", subst.Seq)
		}
		effects = cloned
	}

	// Initialize the world at the first step
	rootHex := bundle.Recording.Steps[0].Root
	hBytes, err := hex.DecodeString(rootHex)
	if err != nil {
		return nil, fmt.Errorf("invalid root hash in bundle: %w", err)
	}

	var h vfs.Hash
	copy(h[:], hBytes)
	world := vfs.Fork(store, vfs.Snapshot{Root: h})

	resolver := journal.WithResolver(func(e journal.Entry) ([]byte, error) {
		return effectValue(store, e)
	})

	r := &RunReplayer{
		store:    store,
		bundle:   bundle,
		replayer: journal.NewReplayer(effects, resolver),
		world:    world,
		stepIdx:  1, // We start checking from step 1 (step 0 is the init state)
		auto:     bundle.Recording.Meta[autoStepMetaKey] == "true",
	}
	r.replayer.SetStep(r.stepIdx)
	return r, nil
}

// Replayer returns the underlying effect replayer.
func (r *RunReplayer) Replayer() *journal.Replayer {
	return r.replayer
}

// World returns the current active world being replayed.
func (r *RunReplayer) World() *vfs.World {
	return r.world
}

// CheckComplete reports a step-mismatch divergence when the agent ended before replaying every recorded step and effect.
func (r *RunReplayer) CheckComplete() error {
	steps := r.bundle.Recording.Steps
	if r.stepIdx < len(steps) {
		return &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("agent stopped after step %d of %d", r.stepIdx-1, len(steps)-1),
			Step:    r.stepIdx,
		}
	}
	if total := len(r.bundle.Recording.Effects); r.effects < total {
		return &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("agent stopped after consuming %d of %d recorded effects", r.effects, total),
			Step:    r.stepIdx,
		}
	}
	return nil
}

// Step verifies the current world against the next expected step in the bundle.
func (r *RunReplayer) Step(name string) (Check, error) {
	if r.stepIdx >= len(r.bundle.Recording.Steps) {
		return Check{}, &journal.DivergenceError{Class: journal.ClassExhausted, Message: "agent executed more steps than recorded", Step: r.stepIdx}
	}

	expectedStep := r.bundle.Recording.Steps[r.stepIdx]
	if expectedStep.Name != name {
		return Check{}, &journal.DivergenceError{Class: journal.ClassStepMismatch, Message: fmt.Sprintf("expected %q, got %q", expectedStep.Name, name), Step: r.stepIdx}
	}

	actualSnap := r.world.Snapshot()

	hBytes, _ := hex.DecodeString(expectedStep.Root)
	var expectedHash vfs.Hash
	copy(expectedHash[:], hBytes)

	chk := Check{
		N:        expectedStep.N,
		Name:     expectedStep.Name,
		Expected: vfs.Snapshot{Root: expectedHash},
		Actual:   actualSnap,
		Match:    expectedHash == actualSnap.Root,
	}

	r.stepIdx++
	r.replayer.SetStep(r.stepIdx)
	if !chk.Match {
		msg := fmt.Sprintf("world hash mismatch: expected %x, got %x", expectedHash[:], actualSnap.Root[:])
		diffs := worldDiff(r.store, chk.Expected, chk.Actual)
		if len(diffs) > 0 {
			msg += " (diff: " + formatFileDiffs(diffs, 10) + ")"
		}
		return chk, &journal.DivergenceError{
			Class:   journal.ClassWorldMismatch,
			Message: msg,
			Step:    chk.N,
			Diff:    diffs,
		}
	}
	return chk, nil
}

func worldDiff(store vfs.Store, expected, actual vfs.Snapshot) []journal.FileDiff {
	changes, err := vfs.Diff(store, expected, actual)
	if err != nil || len(changes) == 0 {
		return nil
	}
	slices.SortFunc(changes, func(a, b vfs.Change) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	diffs := make([]journal.FileDiff, 0, len(changes))
	for _, c := range changes {
		var kind string
		switch c.Kind {
		case vfs.Added:
			kind = "added"
		case vfs.Modified:
			kind = "modified"
		case vfs.Deleted:
			kind = "deleted"
		default:
			kind = "modified"
		}
		diffs = append(diffs, journal.FileDiff{Path: c.Path, Kind: kind})
	}
	return diffs
}

func formatFileDiffs(diffs []journal.FileDiff, limit int) string {
	n := len(diffs)
	shown := n
	if limit > 0 && shown > limit {
		shown = limit
	}
	parts := make([]string, 0, shown+1)
	for _, d := range diffs[:shown] {
		prefix := "~"
		switch d.Kind {
		case "added":
			prefix = "+"
		case "deleted":
			prefix = "-"
		}
		parts = append(parts, prefix+d.Path)
	}
	if n > shown {
		parts = append(parts, fmt.Sprintf("... (+%d more)", n-shown))
	}
	return strings.Join(parts, ", ")
}
