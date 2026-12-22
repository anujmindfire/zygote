package harness

import (
	"encoding/hex"
	"fmt"

	"github.com/mindfiredigital/zygote/trace"
)

// ProtocolVersion is the supported JSON-RPC harness protocol version.
const ProtocolVersion = 1

func negotiateProtocolVersion(version int) (int, error) {
	if version != ProtocolVersion {
		return 0, fmt.Errorf("unsupported harness protocol version %d (supported: %d)", version, ProtocolVersion)
	}
	return ProtocolVersion, nil
}

// RecordHandler bridges the JSON-RPC interface to a trace.RunRecorder.
type RecordHandler struct {
	r               *trace.RunRecorder
	materialiseRoot string
}

// NewRecordHandler creates a new handler for recording.
func NewRecordHandler(r *trace.RunRecorder) *RecordHandler {
	return &RecordHandler{r: r}
}

// SetMaterialiseRoot confines materialise RPC targets to root (NFR-4.1).
func (h *RecordHandler) SetMaterialiseRoot(root string) {
	h.materialiseRoot = root
}

// Handshake validates the negotiated protocol version (FR-6.5).
func (h *RecordHandler) Handshake(version int) (int, error) {
	return negotiateProtocolVersion(version)
}

// Effect records the effect and returns the value back to the agent.
func (h *RecordHandler) Effect(op, key string, value []byte) ([]byte, error) {
	val, _, err := h.EffectChunksWithActor("", op, key, value, nil)
	return val, err
}

// EffectWithActor records the effect for a specific actor and returns the value.
func (h *RecordHandler) EffectWithActor(actor, op, key string, value []byte) ([]byte, error) {
	val, _, err := h.EffectChunksWithActor(actor, op, key, value, nil)
	return val, err
}

// EffectChunks records a streamed effect with its chunk sizes and returns the value back to the agent.
func (h *RecordHandler) EffectChunks(op, key string, value []byte, chunks []int) ([]byte, []int, error) {
	return h.EffectChunksWithActor("", op, key, value, chunks)
}

// EffectChunksWithActor records a streamed effect for a specific actor with its chunk sizes.
func (h *RecordHandler) EffectChunksWithActor(actor, op, key string, value []byte, chunks []int) ([]byte, []int, error) {
	val, _, err := h.r.RecordEffectChunksWithActor(actor, op, key, func() ([]byte, []int, error) {
		return value, chunks, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return val, chunks, nil
}

// Step captures the world state boundary.
func (h *RecordHandler) Step(name string) (*StepResult, error) {
	return h.StepWithParent("", name, nil)
}

// StepWithActor captures the world state boundary for a specific actor.
func (h *RecordHandler) StepWithActor(actor, name string) (*StepResult, error) {
	return h.StepWithParent(actor, name, nil)
}

// StepWithParent captures the world state boundary for a specific actor and parent step ID.
func (h *RecordHandler) StepWithParent(actor, name string, parentID *int) (*StepResult, error) {
	h.r.StepWithParent(name, actor, parentID)

	// Record doesn't match against anything, just returns success.
	// We return the actual hash of the step we just took.
	worldHash := h.r.World().Snapshot().Root
	hashStr := hex.EncodeToString(worldHash[:])

	return &StepResult{
		Match:    true,
		Expected: hashStr,
		Actual:   hashStr,
	}, nil
}
