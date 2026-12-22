package harness

import (
	"encoding/hex"

	"github.com/mindfiredigital/zygote/trace"
)

// ModeReporter is an optional interface a Handler may implement to inform the
// agent of the active execution mode ("replay" or "live") on handshake and effect responses.
type ModeReporter interface {
	Mode() string
}

// ContinueHandler bridges the JSON-RPC interface to a trace.ContinuationRunner,
// replaying steps up to K and then recording live effects from step K onwards.
type ContinueHandler struct {
	c               *trace.ContinuationRunner
	materialiseRoot string
}

var (
	_ Handler             = (*ContinueHandler)(nil)
	_ ModeReporter        = (*ContinueHandler)(nil)
	_ ChunkedHandler      = (*ContinueHandler)(nil)
	_ ActorHandler        = (*ContinueHandler)(nil)
	_ ActorChunkedHandler = (*ContinueHandler)(nil)
	_ ExtendedHandler     = (*ContinueHandler)(nil)
)

// NewContinueHandler creates a handler for partial replay with live continuation.
func NewContinueHandler(c *trace.ContinuationRunner) *ContinueHandler {
	return &ContinueHandler{c: c}
}

// SetMaterialiseRoot confines materialise RPC targets to root (NFR-4.1).
func (h *ContinueHandler) SetMaterialiseRoot(root string) {
	h.materialiseRoot = root
}

// Handshake validates the negotiated protocol version (FR-6.5).
func (h *ContinueHandler) Handshake(version int) (int, error) {
	return negotiateProtocolVersion(version)
}

// Mode reports "live" once the continuation point K has been reached, and "replay" before then.
func (h *ContinueHandler) Mode() string {
	if h.c.IsLive() {
		return "live"
	}
	return "replay"
}

// Effect replays the recorded effect before step K, or records the live value after step K.
func (h *ContinueHandler) Effect(op, key string, value []byte) ([]byte, error) {
	val, _, err := h.EffectChunksWithActor("", op, key, value, nil)
	return val, err
}

// EffectWithActor replays or records an actor-attributed effect across the continuation boundary.
func (h *ContinueHandler) EffectWithActor(actor, op, key string, value []byte) ([]byte, error) {
	val, _, err := h.EffectChunksWithActor(actor, op, key, value, nil)
	return val, err
}

// EffectChunks replays a streamed effect before step K, or records the live streamed effect after step K.
func (h *ContinueHandler) EffectChunks(op, key string, value []byte, chunks []int) ([]byte, []int, error) {
	return h.EffectChunksWithActor("", op, key, value, chunks)
}

// EffectChunksWithActor replays or records an actor-attributed streamed effect across the continuation boundary.
func (h *ContinueHandler) EffectChunksWithActor(actor, op, key string, value []byte, chunks []int) ([]byte, []int, error) {
	return h.c.EffectChunksWithActor(actor, op, key, func() ([]byte, []int, error) {
		return value, chunks, nil
	})
}

// Step verifies a step while at or before step K, or records a new live step afterwards.
// When step K transitions the session into live mode, StepResult.Mode is set to "live".
func (h *ContinueHandler) Step(name string) (*StepResult, error) {
	return h.StepWithParent("", name, nil)
}

// StepWithActor verifies or records an actor-attributed step across the continuation boundary.
func (h *ContinueHandler) StepWithActor(actor, name string) (*StepResult, error) {
	return h.StepWithParent(actor, name, nil)
}

// StepWithParent verifies or records a nested/actor-attributed step across the continuation boundary.
func (h *ContinueHandler) StepWithParent(actor, name string, parentID *int) (*StepResult, error) {
	chk, err := h.c.StepWithParent(name, actor, parentID)
	if err != nil {
		return nil, err
	}
	return &StepResult{
		Match:    chk.Match,
		Expected: hex.EncodeToString(chk.Expected.Root[:]),
		Actual:   hex.EncodeToString(chk.Actual.Root[:]),
		Mode:     h.Mode(),
	}, nil
}

// Close unblocks any actor goroutines waiting in the strict replay scheduler.
func (h *ContinueHandler) Close() {
	if h.c != nil {
		h.c.Close()
	}
}
