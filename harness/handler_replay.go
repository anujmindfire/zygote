package harness

import (
	"encoding/hex"

	"github.com/mindfiredigital/zygote/trace"
)

// ReplayHandler bridges the JSON-RPC interface to a trace.RunReplayer.
type ReplayHandler struct {
	r               *trace.RunReplayer
	materialiseRoot string
}

// NewReplayHandler creates a new handler for replaying.
func NewReplayHandler(r *trace.RunReplayer) *ReplayHandler {
	return &ReplayHandler{r: r}
}

// SetMaterialiseRoot confines materialise RPC targets to root (NFR-4.1).
func (h *ReplayHandler) SetMaterialiseRoot(root string) {
	h.materialiseRoot = root
}

// Handshake validates the negotiated protocol version (FR-6.5).
func (h *ReplayHandler) Handshake(version int) (int, error) {
	return negotiateProtocolVersion(version)
}

// Effect fetches the recorded effect, ignoring the requested value.
func (h *ReplayHandler) Effect(op, key string, _ []byte) ([]byte, error) {
	return h.EffectWithActor("", op, key, nil)
}

// EffectWithActor fetches the recorded effect for a specific actor.
func (h *ReplayHandler) EffectWithActor(actor, op, key string, _ []byte) ([]byte, error) {
	val, _, err := h.r.ReplayEffectChunksWithActor(actor, op, key)
	return val, err
}

// EffectChunks fetches the recorded effect and its chunk sizes, ignoring the requested value and chunks.
func (h *ReplayHandler) EffectChunks(op, key string, _ []byte, _ []int) ([]byte, []int, error) {
	return h.r.ReplayEffectChunks(op, key)
}

// EffectChunksWithActor fetches the recorded effect and its chunk sizes for a specific actor.
func (h *ReplayHandler) EffectChunksWithActor(actor, op, key string, _ []byte, _ []int) ([]byte, []int, error) {
	return h.r.ReplayEffectChunksWithActor(actor, op, key)
}

// Step verifies the agent's world against the recording.
func (h *ReplayHandler) Step(name string) (*StepResult, error) {
	return h.StepWithParent("", name, nil)
}

// StepWithActor verifies the agent's world against the recording for a specific actor.
func (h *ReplayHandler) StepWithActor(actor, name string) (*StepResult, error) {
	return h.StepWithParent(actor, name, nil)
}

// StepWithParent verifies both top-level and nested step world hashes, actor, and parent ID.
func (h *ReplayHandler) StepWithParent(actor, name string, parentID *int) (*StepResult, error) {
	chk, err := h.r.StepWithParent(name, actor, parentID)
	if err != nil {
		return nil, err
	}

	return &StepResult{
		Match:    chk.Match,
		Expected: hex.EncodeToString(chk.Expected.Root[:]),
		Actual:   hex.EncodeToString(chk.Actual.Root[:]),
	}, nil
}

// Close unblocks any actor goroutines waiting in the strict replay scheduler.
func (h *ReplayHandler) Close() {
	if h.r != nil && h.r.Replayer() != nil {
		h.r.Replayer().Close()
	}
}
