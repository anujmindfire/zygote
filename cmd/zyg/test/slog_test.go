package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVerboseSlogWritesToStderrWithoutPollutingJSON(t *testing.T) {
	requireShell(t)
	bundle := replayFixture(t)
	good := fakeAgent(t, "effect|model|k|"+b64Ok, "step|plan", "step|act")

	res := runZygSplit(t, nil, "--verbose", "replay", bundle, "--agent", good, "--json")
	if res.code != 0 {
		t.Fatalf("exit %d: stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
	}

	// stdout must remain valid JSON even with --verbose enabled.
	var payload map[string]any
	if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON under --verbose: %v\nstdout: %q", err, res.stdout)
	}
	if payload["status"] != "match" {
		t.Fatalf("unexpected json status: %v", payload)
	}

	// stderr must contain structured slog output.
	if !strings.Contains(res.stderr, "level=DEBUG") || !strings.Contains(res.stderr, "command=replay") {
		t.Fatalf("expected structured slog debug output on stderr, got: %q", res.stderr)
	}
}
