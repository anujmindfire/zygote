// Package journal provides effects.
package journal

import "fmt"

// Entry represents a single nondeterministic effect recorded during an agent's run.
// This struct strictly conforms to the zygote SRS format specification.
type Entry struct {
	Seq      int      `json:"seq"`
	Actor    string   `json:"actor,omitempty"`
	ActorSeq int      `json:"actor_seq,omitempty"`
	Op       string   `json:"op"`  // e.g., "model", "clock", "tool:<name>", "http"
	Key      string   `json:"key"` // request identity within the category
	Value    []byte   `json:"value"`
	Chunks   [][]byte `json:"chunks,omitempty"` // streaming chunks metadata (FR-2.8)
}

// DivergenceClass represents the taxonomy of divergence defined in SRS §8.4.
type DivergenceClass string

const (
	// ClassEffectMismatch indicates an effect mismatch.
	ClassEffectMismatch DivergenceClass = "effect-mismatch"
	// ClassWorldMismatch indicates mismatch.
	ClassWorldMismatch DivergenceClass = "world-mismatch"
	// ClassStepMismatch indicates mismatch.
	ClassStepMismatch DivergenceClass = "step-mismatch"
	// ClassExhausted indicates exhausted.
	ClassExhausted DivergenceClass = "exhausted"
	// ClassMissingObject indicates missing object.
	ClassMissingObject DivergenceClass = "missing-object"
	// ClassUninstrumented indicates uninstrumented.
	ClassUninstrumented DivergenceClass = "uninstrumented"
)

// DivergenceError is returned during replay when an agent's behavior deviates
// from the recorded timeline.
type DivergenceError struct {
	Class   DivergenceClass
	Message string
	Step    int // the step number where divergence occurred
}

func (e *DivergenceError) Error() string {
	return fmt.Sprintf("divergence [%s] at step %d: %s", e.Class, e.Step, e.Message)
}
