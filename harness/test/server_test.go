package harness_test

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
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
	cases := []struct {
		name  string
		input string
	}{
		{"effect_actor", `{"jsonrpc": "2.0", "method": "effect", "params": {"op": "model", "key": "k1", "value": "SGVsbG8=", "actor": "worker-1"}, "id": 1}` + "\n"},
		{"step_actor", `{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-A", "actor": "worker-1"}, "id": 2}` + "\n"},
		{"step_parent_id", `{"jsonrpc": "2.0", "method": "step", "params": {"name": "step-B", "parent_id": 0}, "id": 3}` + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			h := &mockHandler{}
			srv := harness.NewServer(strings.NewReader(tc.input), &out, h)

			if err := srv.Serve(); err == nil {
				t.Fatalf("expected Serve to fail closed on unsupported %s", tc.name)
			}
			line := strings.TrimSpace(out.String())
			if !strings.Contains(line, `"error"`) || !strings.Contains(line, `-32602`) {
				t.Errorf("expected JSON-RPC ErrInvalidParams error, got: %s", line)
			}
			if h.opCalled {
				t.Error("Effect must not be called when actor is unsupported")
			}
		})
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

func TestServerStrictSchedulerNoDeadlock(t *testing.T) {
	// Recorded schedule: actor-A first, actor-B second.
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, err := rec.Recorder().RecordWithActor("actor-A", "model", "qA", func() ([]byte, error) {
		return []byte("resA"), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rec.Recorder().RecordWithActor("actor-B", "tool", "qB", func() ([]byte, error) {
		return []byte("resB"), nil
	}); err != nil {
		t.Fatal(err)
	}
	rec.Step("done")

	bundle := trace.Bundle{Recording: rec.Recording(), Store: store}
	replayer, err := trace.Replay(store, &bundle)
	if err != nil {
		t.Fatal(err)
	}
	replayer.Replayer().SetTimeout(2 * time.Second)

	// Send actor-B BEFORE actor-A over stdio; a serial server would deadlock waiting
	// on actor-B and never read actor-A. Per-actor queues must complete cleanly.
	input := `{"jsonrpc":"2.0","method":"effect","params":{"op":"tool","key":"qB","actor":"actor-B"},"id":1}
{"jsonrpc":"2.0","method":"effect","params":{"op":"model","key":"qA","actor":"actor-A"},"id":2}
`
	var out bytes.Buffer
	srv := harness.NewServer(strings.NewReader(input), &out, harness.NewReplayHandler(replayer))
	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed (deadlock or divergence): %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d: %v", len(lines), lines)
	}
}

func TestHandshakeVersionNegotiation(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":99}}` + "\n")
	var out bytes.Buffer
	srv := harness.NewServer(in, &out, harness.NewRecordHandler(r))
	if err := srv.Serve(); err == nil {
		t.Fatal("expected Serve to fail closed on unsupported handshake version 99")
	}
	if !strings.Contains(out.String(), "unsupported harness protocol version 99") {
		t.Fatalf("expected version error in JSON-RPC response, got: %s", out.String())
	}
}

func TestHandshakeRequiredAndProtocolFailClosed(t *testing.T) {
	t.Run("effect_before_handshake_fails_closed", func(t *testing.T) {
		store := vfs.NewMemStore()
		r := trace.Record(store)
		in := strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"effect","params":{"op":"model","key":"k1","value":"b2s="}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"step","params":{"name":"after-error"}}` + "\n",
		)
		var out bytes.Buffer
		srv := harness.NewServer(in, &out, harness.NewRecordHandler(r))
		srv.SetRequireHandshake(true)
		if err := srv.Serve(); err == nil {
			t.Fatal("expected Serve to fail closed when effect precedes handshake")
		}
		if !strings.Contains(out.String(), "handshake required") {
			t.Fatalf("expected handshake required error response, got: %s", out.String())
		}
		if len(r.Recording().Effects) != 0 || len(r.Recording().Steps) != 0 {
			t.Fatalf("expected zero state mutation after protocol failure, got %d effects, %d steps",
				len(r.Recording().Effects), len(r.Recording().Steps))
		}
	})

	t.Run("valid_handshake_then_operations_succeed", func(t *testing.T) {
		store := vfs.NewMemStore()
		r := trace.Record(store)
		in := strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"effect","params":{"op":"model","key":"k1","value":"b2s="}}` + "\n" +
				`{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"s1"}}` + "\n",
		)
		var out bytes.Buffer
		srv := harness.NewServer(in, &out, harness.NewRecordHandler(r))
		srv.SetRequireHandshake(true)
		if err := srv.Serve(); err != nil {
			t.Fatalf("unexpected error after valid handshake: %v", err)
		}
		if len(r.Recording().Effects) != 1 || len(r.Recording().Steps) != 1 {
			t.Fatalf("expected 1 effect and 1 step, got %d and %d", len(r.Recording().Effects), len(r.Recording().Steps))
		}
	})

	for _, tc := range []struct {
		name   string
		frames string
	}{
		{
			name:   "malformed_handshake_params",
			frames: `{"jsonrpc":"2.0","id":1,"method":"handshake","params":"bad"}` + "\n",
		},
		{
			name: "malformed_effect_params",
			frames: `{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"effect","params":"bad"}` + "\n" +
				`{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"never"}}` + "\n",
		},
		{
			name: "malformed_step_params",
			frames: `{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"step","params":"bad"}` + "\n" +
				`{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"never"}}` + "\n",
		},
		{
			name: "malformed_input_params",
			frames: `{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"input","params":"bad"}` + "\n" +
				`{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"never"}}` + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := vfs.NewMemStore()
			r := trace.Record(store)
			var out bytes.Buffer
			srv := harness.NewServer(strings.NewReader(tc.frames), &out, harness.NewRecordHandler(r))
			srv.SetRequireHandshake(true)
			if err := srv.Serve(); err == nil {
				t.Fatalf("expected %s to fail closed", tc.name)
			}
			if !strings.Contains(out.String(), `-32602`) {
				t.Fatalf("expected -32602 JSON-RPC error response for %s, got: %s", tc.name, out.String())
			}
			if len(r.Recording().Steps) != 0 {
				t.Fatalf("step must not be recorded after %s", tc.name)
			}
		})
	}
}

func TestExtendedFSNotificationErrorEmitsNoResponse(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	// Notification (no "id") for fs.read of a nonexistent file must fail without emitting a JSON-RPC response.
	frames := `{"jsonrpc":"2.0","method":"fs.read","params":{"path":"missing.txt"}}` + "\n"
	var out bytes.Buffer
	srv := harness.NewServer(strings.NewReader(frames), &out, harness.NewRecordHandler(r))
	if err := srv.Serve(); err == nil {
		t.Fatal("expected Serve to return error for failed fs.read")
	}
	if out.Len() != 0 {
		t.Fatalf("JSON-RPC 2.0 notification must not emit a response, got: %q", out.String())
	}
}
