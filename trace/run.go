package trace

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/vfs"
)

// RunRecorder orchestrates the agent's live filesystem (World) and its
// nondeterministic effects (Journal), allowing discrete Steps to be captured.
// All exported methods are safe for concurrent use by multiple goroutines.
type RunRecorder struct {
	mu       sync.Mutex
	store    vfs.Store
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
		store:   store,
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
	r.mu.Lock()
	defer r.mu.Unlock()
	r.meta[key] = value
}

// World returns the live Virtual File System the agent is currently editing.
func (r *RunRecorder) World() *vfs.World {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.world
}

// Recorder returns the journal for logging nondeterministic effects.
func (r *RunRecorder) Recorder() *journal.Recorder {
	return r.journal
}

// Step captures the current world state and effect count as a named boundary.
func (r *RunRecorder) Step(name string) {
	r.StepWithParent(name, "", nil)
}

// StepWithActor captures the current world state and effect count as a named boundary for an actor.
func (r *RunRecorder) StepWithActor(name, actor string) {
	r.StepWithParent(name, actor, nil)
}

// StepWithParent captures the current world state and effect count as a named boundary,
// attributing it to an actor and an optional parent step ID (FR-3.10).
func (r *RunRecorder) StepWithParent(name, actor string, parentID *int) {
	r.addStepWithParent(name, actor, parentID, nil)
}

func (r *RunRecorder) addStep(name, actor string, metadata map[string]string) *Step {
	return r.addStepWithParent(name, actor, nil, metadata)
}

func (r *RunRecorder) addStepWithParent(name, actor string, parentID *int, metadata map[string]string) *Step {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.addStepWithParentLocked(name, actor, parentID, metadata)
}

func (r *RunRecorder) addStepWithParentLocked(name, actor string, parentID *int, metadata map[string]string) *Step {
	snap := r.world.Snapshot()
	effs := r.journal.Len()

	step := Step{
		N:        r.stepBase,
		Name:     name,
		Root:     hex.EncodeToString(snap.Root[:]),
		Effects:  effs,
		Actor:    actor,
		ParentID: parentID,
		Metadata: metadata,
	}

	r.steps = append(r.steps, step)
	r.stepBase++
	return &step
}

// LastStep returns the most recently recorded step in O(1) time without rebuilding the step tree or copying the journal.
func (r *RunRecorder) LastStep() (Step, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steps) == 0 {
		return Step{}, false
	}
	return r.steps[len(r.steps)-1], true
}

// StepAt returns the recorded step at index n and the total step count without
// copying the effect journal or rebuilding the full Recording.
func (r *RunRecorder) StepAt(n int) (Step, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := len(r.steps)
	if n < 0 || n >= total {
		return Step{}, total, false
	}
	return r.steps[n], total, true
}

// Recording returns the finalized manifest of all steps and effects.
// Steps are structured into a hierarchical step tree (FR-3.10).
func (r *RunRecorder) Recording() Recording {
	r.mu.Lock()
	metaCopy := make(map[string]string, len(r.meta))
	maps.Copy(metaCopy, r.meta)
	steps := BuildStepTree(r.steps)
	r.mu.Unlock()

	return Recording{
		Version:       1,
		HashAlgorithm: "blake3",
		Producer:      "zygote-cli",
		Meta:          metaCopy,
		Steps:         steps,
		Effects:       r.journal.Entries(),
	}
}

// BuildStepTree builds a hierarchical step tree from a slice of steps.
// Top-level steps (ParentID == nil) are returned with their nested descendants
// populated in Children recursively. If all steps are already top-level, it returns them as-is.
func BuildStepTree(steps []Step) []Step {
	if len(steps) == 0 {
		return nil
	}

	hasParent := false
	for _, s := range steps {
		if s.ParentID != nil {
			hasParent = true
			break
		}
	}
	if !hasParent {
		out := make([]Step, len(steps))
		copy(out, steps)
		return out
	}

	// Group children by parent ID
	childrenOf := make(map[int][]Step)
	byID := make(map[int]Step, len(steps))
	for _, s := range steps {
		sCopy := s
		sCopy.Children = nil
		byID[s.N] = sCopy
		if s.ParentID != nil {
			childrenOf[*s.ParentID] = append(childrenOf[*s.ParentID], sCopy)
		}
	}

	visited := make(map[int]bool, len(steps))
	var attachChildren func(s Step) Step
	attachChildren = func(s Step) Step {
		visited[s.N] = true
		directChildren := childrenOf[s.N]
		if len(directChildren) == 0 {
			s.Children = nil
			return s
		}
		var attached []Step
		for _, child := range directChildren {
			if visited[child.N] {
				continue // break ParentID cycle
			}
			attached = append(attached, attachChildren(child))
		}
		s.Children = attached
		return s
	}

	var rootSteps []Step
	for _, s := range steps {
		if visited[s.N] {
			continue
		}
		if s.ParentID == nil {
			rootSteps = append(rootSteps, attachChildren(s))
		} else if _, ok := byID[*s.ParentID]; !ok {
			// Orphan step whose parent was not found: preserve at root
			rootSteps = append(rootSteps, attachChildren(s))
		}
	}
	// Preserve any disconnected cycle nodes at root rather than dropping them.
	for _, s := range steps {
		if !visited[s.N] {
			rootSteps = append(rootSteps, attachChildren(s))
		}
	}

	return rootSteps
}

// FlattenSteps extracts all steps from a hierarchical tree in chronological order by N.
func FlattenSteps(steps []Step) []Step {
	var out []Step
	var walk func(s Step)
	walk = func(s Step) {
		stepCopy := s
		stepCopy.Children = nil
		out = append(out, stepCopy)
		for _, child := range s.Children {
			walk(child)
		}
	}
	for _, s := range steps {
		walk(s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].N < out[j].N
	})
	return out
}

// AllSteps returns all steps in the recording flattened in chronological order.
func (r Recording) AllSteps() []Step {
	return FlattenSteps(r.Steps)
}

// RunReplayer orchestrates the replay of a run, checking step boundaries against a Bundle.
type RunReplayer struct {
	mu            sync.Mutex
	store         vfs.Store
	bundle        *Bundle
	replayer      *journal.Replayer
	world         *vfs.World
	allSteps      []Step
	stepIdx       int
	effects       int
	auto          bool
	codeUnchanged bool
	subst         *Substitution
}

// Replay initializes a RunReplayer from a Bundle.
func Replay(store vfs.Store, bundle *Bundle) (*RunReplayer, error) {
	return ReplayWithSubstitution(store, bundle, nil)
}

// ReplayWithSubstitution initializes a RunReplayer from a Bundle, optionally applying
// an in-memory substitution of a recorded effect (FR-5.7).
// The substitution is strictly in-memory and never alters the original bundle or storage objects.
// If the substituted effect had streaming chunks (FR-2.8), they are dropped; if its
// original value was stored in CAS (FR-2.9), the reference is cleared in favor of the
// substituted in-memory bytes.
func ReplayWithSubstitution(store vfs.Store, bundle *Bundle, subst *Substitution) (*RunReplayer, error) {
	allSteps := bundle.Recording.AllSteps()
	if len(allSteps) == 0 {
		return nil, errors.New("bundle has no steps")
	}

	// Initialize the world at the first step
	h, err := vfs.ParseHash(allSteps[0].Root)
	if err != nil {
		return nil, fmt.Errorf("invalid root hash in bundle: %w", err)
	}
	world := vfs.Fork(store, vfs.Snapshot{Root: h})

	resolver := journal.WithResolver(func(e journal.Entry) ([]byte, error) {
		return effectValue(store, e)
	})

	replayer := journal.NewReplayer(bundle.Recording.Effects, resolver)
	if subst != nil {
		if err := replayer.Substitute(subst.Seq, subst.Value); err != nil {
			return nil, err
		}
	}

	r := &RunReplayer{
		store:    store,
		bundle:   bundle,
		replayer: replayer,
		world:    world,
		allSteps: allSteps,
		stepIdx:  1, // We start checking from step 1 (step 0 is the init state)
		auto:     bundle.Recording.Meta[autoStepMetaKey] == "true",
		subst:    subst,
	}
	r.replayer.SetStep(r.stepIdx)
	return r, nil
}

// Substitution returns the active effect substitution applied to this replay session, or nil if none.
func (r *RunReplayer) Substitution() *Substitution {
	return r.subst
}

// Replayer returns the underlying effect replayer.
func (r *RunReplayer) Replayer() *journal.Replayer {
	return r.replayer
}

// World returns the current active world being replayed.
func (r *RunReplayer) World() *vfs.World {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.world
}

// CheckComplete reports a step-mismatch divergence when the agent ended before replaying every recorded step and effect.
func (r *RunReplayer) CheckComplete() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := r.allSteps
	if r.stepIdx < len(steps) {
		return &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("agent stopped after step %d of %d", r.stepIdx-1, len(steps)-1),
			Step:    r.stepIdx,
		}
	}
	if total := len(r.bundle.Recording.Effects); max(r.effects, r.replayer.Consumed()) < total {
		consumed := max(r.effects, r.replayer.Consumed())
		return &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("agent stopped after consuming %d of %d recorded effects", consumed, total),
			Step:    r.stepIdx,
		}
	}
	return nil
}

// SetCodeUnchanged marks the replay as executing identical agent code so that a
// world-hash divergence after identical effects is classified as ClassUninstrumented (SRS §8.4).
func (r *RunReplayer) SetCodeUnchanged(unchanged bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.codeUnchanged = unchanged
}

// Step verifies the current world against the next expected step in the bundle.
func (r *RunReplayer) Step(name string) (Check, error) {
	return r.StepWithParent(name, "", nil)
}

// StepWithActor verifies the current world against the next expected step in the bundle,
// validating the actor if attributed.
func (r *RunReplayer) StepWithActor(name, actor string) (Check, error) {
	return r.StepWithParent(name, actor, nil)
}

// StepWithParent verifies both top-level and nested step world hashes, actor,
// and parent step ID during replay (FR-3.10).
func (r *RunReplayer) StepWithParent(name, actor string, parentID *int) (Check, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stepIdx >= len(r.allSteps) {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassExhausted,
			Message: "agent executed more steps than recorded",
			Step:    r.stepIdx,
		}
	}

	expectedStep := r.allSteps[r.stepIdx]
	if expectedStep.Name != name {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("expected %q, got %q", expectedStep.Name, name),
			Step:    r.stepIdx,
		}
	}

	if expectedStep.Actor != actor {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("step %q expected actor %q, got %q", name, expectedStep.Actor, actor),
			Step:    r.stepIdx,
		}
	}

	if (expectedStep.ParentID == nil) != (parentID == nil) ||
		(expectedStep.ParentID != nil && parentID != nil && *expectedStep.ParentID != *parentID) {
		return Check{}, &journal.DivergenceError{
			Class:   journal.ClassStepMismatch,
			Message: fmt.Sprintf("step %q parent_id mismatch: expected %v, got %v", name, expectedStep.ParentID, parentID),
			Step:    r.stepIdx,
		}
	}

	actualSnap := r.world.Snapshot()

	expectedHash, err := vfs.ParseHash(expectedStep.Root)
	if err != nil {
		return Check{}, fmt.Errorf("%w: step %d (%s)", ErrInvalidStepRoot, expectedStep.N, expectedStep.Name)
	}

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
		class := journal.ClassWorldMismatch
		if r.codeUnchanged || (r.bundle != nil && r.bundle.Recording.Meta["code_unchanged"] == "true") {
			class = journal.ClassUninstrumented
		}
		return chk, &journal.DivergenceError{
			Class:   class,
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
