package harness_test

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/mindfire-test/zygote/harness"
)

type mockHandler struct {
	mu       sync.Mutex
	opCalled bool
}

func (m *mockHandler) Handshake(version int) (int, error) { return version, nil }
func (m *mockHandler) Effect(_, _ string, value []byte) ([]byte, error) {
	m.mu.Lock()
	m.opCalled = true
	m.mu.Unlock()
	return value, nil
}
func (m *mockHandler) Step(_ string) (*harness.StepResult, error) {
	return &harness.StepResult{Match: true}, nil
}

func TestServerGarbageLog(t *testing.T) {
	// A stream with raw agent logs mixed with JSON-RPC
	input := `Loading AI models...
{"jsonrpc": "2.0", "method": "effect", "params": {"op": "model", "key": "prompt-1", "value": "SGVsbG8="}, "id": 1}
Agent finished.
`
	in := strings.NewReader(input)
	var out bytes.Buffer

	h := &mockHandler{}
	srv := harness.NewServer(in, &out, h)

	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	h.mu.Lock()
	called := h.opCalled
	h.mu.Unlock()

	if !called {
		t.Fatal("Expected Effect handler to be called despite garbage logs")
	}

	if !strings.Contains(out.String(), "result") {
		t.Errorf("Expected valid JSON-RPC response, got: %s", out.String())
	}
}

type mockActorHandler struct {
	mockHandler
	mu            sync.Mutex
	lastActor     string
	lastStepActor string
	lastParentID  *int
}

func (m *mockActorHandler) EffectWithActor(actor, op, key string, value []byte) ([]byte, error) {
	m.mu.Lock()
	m.lastActor = actor
	m.mu.Unlock()
	return m.Effect(op, key, value)
}

func (m *mockActorHandler) StepWithActor(actor, name string) (*harness.StepResult, error) {
	return m.StepWithParent(actor, name, nil)
}

func (m *mockActorHandler) StepWithParent(actor, name string, parentID *int) (*harness.StepResult, error) {
	m.mu.Lock()
	m.lastStepActor = actor
	m.lastParentID = parentID
	m.mu.Unlock()
	return m.Step(name)
}

func TestServerMultiActor(t *testing.T) {
	input := `{"jsonrpc": "2.0", "method": "effect", "params": {"op": "model", "key": "k1", "value": "SGVsbG8=", "actor": "worker-1"}, "id": 1}
{"jsonrpc": "2.0", "method": "effect", "params": {"op": "tool", "key": "k2", "value": "V29ybGQ=", "thread_id": "thread-2"}, "id": 2}
{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-A", "actor": "worker-1"}, "id": 3}
`
	in := strings.NewReader(input)
	var out bytes.Buffer

	h := &mockActorHandler{}
	srv := harness.NewServer(in, &out, h)

	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("Expected 3 responses, got %d: %v", len(lines), lines)
	}
}

func TestServerActorUnsupportedError(t *testing.T) {
	input := `{"jsonrpc": "2.0", "method": "effect", "params": {"op": "model", "key": "k1", "value": "SGVsbG8=", "actor": "worker-1"}, "id": 1}
{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-A", "actor": "worker-1"}, "id": 2}
{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-B", "parent_id": 0}, "id": 3}
`
	var out bytes.Buffer
	h := &mockHandler{}
	srv := harness.NewServer(strings.NewReader(input), &out, h)

	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("Expected 3 responses, got %d: %v", len(lines), lines)
	}
	for i, line := range lines {
		if !strings.Contains(line, `"error"`) || !strings.Contains(line, `-32602`) {
			t.Errorf("response %d: expected JSON-RPC ErrInvalidParams error, got: %s", i+1, line)
		}
	}
	if h.opCalled {
		t.Error("Effect must not be called when actor is unsupported")
	}
}

func TestServerActorPrecedence(t *testing.T) {
	input := `{"jsonrpc": "2.0", "method": "effect", "params": {"op": "model", "key": "k1", "value": "SGVsbG8=", "actor": "primary", "thread_id": "alias"}, "id": 1}
{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-A", "actor": "primary-step", "thread_id": "alias-step"}, "id": 2}
`
	var out bytes.Buffer
	h := &mockActorHandler{}
	srv := harness.NewServer(strings.NewReader(input), &out, h)

	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	if h.lastActor != "primary" {
		t.Errorf("effect actor = %q, want %q", h.lastActor, "primary")
	}
	if h.lastStepActor != "primary-step" {
		t.Errorf("step actor = %q, want %q", h.lastStepActor, "primary-step")
	}
}
