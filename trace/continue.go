package trace

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"sync"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/vfs"
)

// Metadata keys recorded on bundles produced by partial replay with live continuation (FR-5.10).
const (
	ContinuedFromBundleMetaKey = "continued_from_bundle"
	ContinuedFromStepMetaKey   = "continued_from_step"
)

// ContinuationRunner replays a recording purely up to step K, then switches to
// live recording mode from step K onwards (SRS FR-5.10).
type ContinuationRunner struct {
	mu           sync.Mutex
	store        vfs.Store
	bundle       *Bundle
	replayer     *RunReplayer
	recorder     *RunRecorder
	untilStep    int
	sourceBundle string
	live         bool
}

// ContinueFromStep initializes a partial replay that verifies steps 0..untilStep
// against bundle and then transitions to live recording. untilStep must be a valid
// step index in bundle.Recording.Steps; otherwise ContinueFromStep fails closed.
func ContinueFromStep(store vfs.Store, bundle *Bundle, untilStep int, sourceBundle string) (*ContinuationRunner, error) {
	allSteps := bundle.Recording.AllSteps()
	if len(allSteps) == 0 {
		return nil, errors.New("bundle has no steps")
	}
	if untilStep < 0 || untilStep >= len(allSteps) {
		return nil, fmt.Errorf("continuation step %d out of range [0, %d]", untilStep, len(allSteps)-1)
	}

	replayer, err := Replay(store, bundle)
	if err != nil {
		return nil, err
	}

	c := &ContinuationRunner{
		store:        store,
		bundle:       bundle,
		replayer:     replayer,
		untilStep:    untilStep,
		sourceBundle: sourceBundle,
	}

	// Step 0 is already initialized by Replay; if untilStep == 0, enter live mode immediately.
	if untilStep == 0 {
		if err := c.enterLiveLocked(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// IsLive reports whether the runner has passed step K and is recording live effects.
func (c *ContinuationRunner) IsLive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live
}

// UntilStep returns the step K at which replay transitions to live execution.
func (c *ContinuationRunner) UntilStep() int {
	return c.untilStep
}

// World returns the active VFS world (replayer world before K, recorder world after K).
func (c *ContinuationRunner) World() *vfs.World {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		return c.recorder.World()
	}
	return c.replayer.World()
}

// WithWorld executes fn with exclusive access to the active VFS world,
// serializing filesystem operations against step verification and live transitions.
func (c *ContinuationRunner) WithWorld(fn func(w *vfs.World) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		return fn(c.recorder.World())
	}
	return fn(c.replayer.World())
}

// Effect replays a recorded effect before step K, or records a live effect after step K.
func (c *ContinuationRunner) Effect(op, key string, liveFn func() ([]byte, error)) ([]byte, error) {
	val, _, err := c.EffectChunks(op, key, func() ([]byte, []int, error) {
		v, err := liveFn()
		return v, nil, err
	})
	return val, err
}

// EffectChunks replays a recorded streamed effect before step K, or records a live streamed
// effect after step K. In auto-step mode, if a tool effect closes step K during replay,
// the runner transitions to live mode immediately after verifying step K.
func (c *ContinuationRunner) EffectChunks(op, key string, liveFn func() ([]byte, []int, error)) ([]byte, []int, error) {
	return c.EffectChunksWithActor("", op, key, liveFn)
}

// EffectChunksWithActor replays an actor-attributed streamed effect before step K,
// or records a live actor-attributed streamed effect after step K.
func (c *ContinuationRunner) EffectChunksWithActor(actor, op, key string, liveFn func() ([]byte, []int, error)) ([]byte, []int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		val, chunks, _, err := c.recorder.recordEffectChunksWithActor(actor, op, key, liveFn)
		if err != nil {
			return nil, nil, err
		}
		return val, chunks, nil
	}

	val, chunks, err := c.replayer.ReplayEffectChunksWithActor(actor, op, key)
	if err != nil {
		return nil, nil, err
	}

	// In auto-step mode, a tool effect may have just closed and verified untilStep.
	c.replayer.mu.Lock()
	curStepIdx := c.replayer.stepIdx
	c.replayer.mu.Unlock()
	if curStepIdx > c.untilStep {
		if err := c.enterLiveLocked(); err != nil {
			return nil, nil, err
		}
	}
	return val, chunks, nil
}

// Step verifies a step against the recording while at or before step K, or records
// a new live step once in live mode.
func (c *ContinuationRunner) Step(name string) (Check, error) {
	return c.StepWithParent(name, "", nil)
}

// StepWithParent verifies an actor/parent-attributed step while at or before step K,
// or records a new live step once in live mode.
func (c *ContinuationRunner) StepWithParent(name, actor string, parentID *int) (Check, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		c.recorder.StepWithParent(name, actor, parentID)
		snap := c.recorder.World().Snapshot()
		last, _ := c.recorder.LastStep()
		return Check{
			N:        last.N,
			Name:     name,
			Expected: snap,
			Actual:   snap,
			Match:    true,
		}, nil
	}

	chk, err := c.replayer.StepWithParent(name, actor, parentID)
	if err != nil {
		return chk, err
	}
	if chk.N >= c.untilStep {
		if err := c.enterLiveLocked(); err != nil {
			return chk, err
		}
	}
	return chk, nil
}

// Input restores a recorded input step while at or before step K (never invoking loader, FR-3.3),
// or records a new live input step via loader once in live mode (FR-3.2).
func (c *ContinuationRunner) Input(name string, loader func(w *vfs.World) error) (Check, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		if err := c.recorder.Input(name, loader); err != nil {
			return Check{}, err
		}
		snap := c.recorder.World().Snapshot()
		last, _ := c.recorder.LastStep()
		return Check{
			N:        last.N,
			Name:     name,
			Expected: snap,
			Actual:   snap,
			Match:    true,
		}, nil
	}

	chk, err := c.replayer.Input(name, nil)
	if err != nil {
		return chk, err
	}
	if chk.N >= c.untilStep {
		if err := c.enterLiveLocked(); err != nil {
			return chk, err
		}
	}
	return chk, nil
}

// Close unblocks any actor goroutines waiting in the strict replay scheduler.
func (c *ContinuationRunner) Close() {
	if c.replayer != nil && c.replayer.Replayer() != nil {
		c.replayer.Replayer().Close()
	}
}

// CheckReached returns a step-mismatch divergence if the agent exited before reaching step K.
func (c *ContinuationRunner) CheckReached() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		return nil
	}
	c.replayer.mu.Lock()
	curStepIdx := c.replayer.stepIdx
	c.replayer.mu.Unlock()
	return &journal.DivergenceError{
		Class:   journal.ClassStepMismatch,
		Message: fmt.Sprintf("agent stopped after step %d before reaching continuation step %d", curStepIdx-1, c.untilStep),
		Step:    curStepIdx,
	}
}

// Finish flushes any trailing auto-step on the live recorder.
func (c *ContinuationRunner) Finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live && c.recorder != nil {
		c.recorder.Finish()
	}
}

// Recording returns the combined Recording (replayed steps 0..K + live steps K+1..N).
// If live mode has not been entered yet, it returns the replayed prefix only.
func (c *ContinuationRunner) Recording() Recording {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.recorder == nil {
		c.replayer.mu.Lock()
		stepIdx := c.replayer.stepIdx
		consumed := c.replayer.effects
		c.replayer.mu.Unlock()
		rec := c.bundle.Recording
		allSteps := rec.AllSteps()
		if stepIdx > len(allSteps) {
			stepIdx = len(allSteps)
		}
		rec.Steps = append([]Step(nil), allSteps[:stepIdx]...)
		if consumed > len(rec.Effects) {
			consumed = len(rec.Effects)
		}
		rec.Effects = append([]journal.Entry(nil), rec.Effects[:consumed]...)
		return rec
	}
	rec := c.recorder.Recording()
	if c.bundle.Recording.Fidelity != nil {
		f := *c.bundle.Recording.Fidelity
		f.Limitations = append([]string(nil), f.Limitations...)
		rec.Fidelity = &f
	}
	return rec
}

func (c *ContinuationRunner) enterLiveLocked() error {
	if c.live {
		return nil
	}

	// Resolve all replayed effects consumed up to step K into raw bytes so the new
	// recording's journal is self-contained (including any CAS-spilled prefix effects).
	c.replayer.mu.Lock()
	consumed := c.replayer.effects
	c.replayer.mu.Unlock()
	if consumed > len(c.bundle.Recording.Effects) {
		consumed = len(c.bundle.Recording.Effects)
	}
	prefixEffects := make([]journal.Entry, consumed)
	for i := 0; i < consumed; i++ {
		e := c.bundle.Recording.Effects[i]
		val, err := effectValue(c.store, e)
		if err != nil {
			return fmt.Errorf("resolving replayed effect %d: %w", e.Seq, err)
		}
		prefixEffects[i] = journal.Entry{
			Seq:      i,
			Actor:    e.Actor,
			ActorSeq: e.ActorSeq,
			Op:       e.Op,
			Key:      e.Key,
			Value:    append([]byte(nil), val...),
			Chunks:   append([]int(nil), e.Chunks...),
		}
	}

	// Copy steps 0..untilStep from the original recording.
	allSteps := c.bundle.Recording.AllSteps()
	prefixSteps := make([]Step, c.untilStep+1)
	for i := 0; i <= c.untilStep; i++ {
		s := allSteps[i]
		if len(s.Metadata) > 0 {
			s.Metadata = maps.Clone(s.Metadata)
		}
		if s.ParentID != nil {
			p := *s.ParentID
			s.ParentID = &p
		}
		prefixSteps[i] = s
	}

	meta := make(map[string]string)
	if len(c.bundle.Recording.Meta) > 0 {
		maps.Copy(meta, c.bundle.Recording.Meta)
	}
	if c.sourceBundle != "" {
		meta[ContinuedFromBundleMetaKey] = c.sourceBundle
	}
	meta[ContinuedFromStepMetaKey] = strconv.Itoa(c.untilStep)

	snap := c.replayer.World().Snapshot()
	// Ensure step K's root matches the verified snapshot.
	prefixSteps[c.untilStep].Root = hex.EncodeToString(snap.Root[:])
	prefixSteps[c.untilStep].Effects = consumed

	c.recorder = &RunRecorder{
		store:    c.store,
		world:    vfs.Fork(c.store, snap),
		journal:  journal.NewRecorderFrom(prefixEffects),
		steps:    prefixSteps,
		meta:     meta,
		stepBase: c.untilStep + 1,
		auto:     c.bundle.Recording.Meta[autoStepMetaKey] == "true",
	}
	c.live = true
	return nil
}
