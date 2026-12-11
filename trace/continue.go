package trace

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strconv"

	"github.com/mindfire/zygote/journal"
	"github.com/mindfire/zygote/vfs"
)

// Metadata keys recorded on bundles produced by partial replay with live continuation (FR-5.10).
const (
	ContinuedFromBundleMetaKey = "continued_from_bundle"
	ContinuedFromStepMetaKey   = "continued_from_step"
)

// ContinuationRunner replays a recording purely up to step K, then switches to
// live recording mode from step K onwards (SRS FR-5.10).
type ContinuationRunner struct {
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
		if err := c.enterLive(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// IsLive reports whether the runner has passed step K and is recording live effects.
func (c *ContinuationRunner) IsLive() bool {
	return c.live
}

// UntilStep returns the step K at which replay transitions to live execution.
func (c *ContinuationRunner) UntilStep() int {
	return c.untilStep
}

// World returns the active VFS world (replayer world before K, recorder world after K).
func (c *ContinuationRunner) World() *vfs.World {
	if c.live {
		return c.recorder.World()
	}
	return c.replayer.World()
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
	if c.live {
		val, _, err := c.recorder.RecordEffectChunks(op, key, liveFn)
		if err != nil {
			return nil, nil, err
		}
		entries := c.recorder.Recorder().Entries()
		var chunks []int
		if len(entries) > 0 {
			chunks = entries[len(entries)-1].Chunks
		}
		return val, chunks, nil
	}

	val, chunks, err := c.replayer.ReplayEffectChunks(op, key)
	if err != nil {
		return nil, nil, err
	}

	// In auto-step mode, a tool effect may have just closed and verified untilStep.
	if c.replayer.stepIdx > c.untilStep {
		if err := c.enterLive(); err != nil {
			return nil, nil, err
		}
	}
	return val, chunks, nil
}

// Step verifies a step against the recording while at or before step K, or records
// a new live step once in live mode.
func (c *ContinuationRunner) Step(name string) (Check, error) {
	if c.live {
		c.recorder.Step(name)
		snap := c.recorder.World().Snapshot()
		n := len(c.recorder.steps) - 1
		return Check{
			N:        n,
			Name:     name,
			Expected: snap,
			Actual:   snap,
			Match:    true,
		}, nil
	}

	chk, err := c.replayer.Step(name)
	if err != nil {
		return chk, err
	}
	if chk.N >= c.untilStep {
		if err := c.enterLive(); err != nil {
			return chk, err
		}
	}
	return chk, nil
}

// CheckReached returns a step-mismatch divergence if the agent exited before reaching step K.
func (c *ContinuationRunner) CheckReached() error {
	if c.live {
		return nil
	}
	return &journal.DivergenceError{
		Class:   journal.ClassStepMismatch,
		Message: fmt.Sprintf("agent stopped after step %d before reaching continuation step %d", c.replayer.stepIdx-1, c.untilStep),
		Step:    c.replayer.stepIdx,
	}
}

// Finish flushes any trailing auto-step on the live recorder.
func (c *ContinuationRunner) Finish() {
	if c.live && c.recorder != nil {
		c.recorder.Finish()
	}
}

// Recording returns the combined Recording (replayed steps 0..K + live steps K+1..N).
func (c *ContinuationRunner) Recording() Recording {
	rec := c.recorder.Recording()
	if c.bundle.Recording.Fidelity != nil {
		f := *c.bundle.Recording.Fidelity
		f.Limitations = append([]string(nil), f.Limitations...)
		rec.Fidelity = &f
	}
	return rec
}

func (c *ContinuationRunner) enterLive() error {
	if c.live {
		return nil
	}

	// Resolve all replayed effects consumed up to step K into raw bytes so the new
	// recording's journal is self-contained (including any CAS-spilled prefix effects).
	consumed := c.replayer.effects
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
