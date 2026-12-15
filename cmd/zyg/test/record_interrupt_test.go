package cli_test

import (
	"path/filepath"
	"testing"

	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
)

// TestRecordAgentKilledMidRunProducesValidBundle verifies SRS §11.3 and NFR-3.6:
// when a harness client crashes or is killed mid-run, zyg record exits non-zero
// yet still flushes a cryptographically valid bundle containing the steps completed so far.
func TestRecordAgentKilledMidRunProducesValidBundle(t *testing.T) {
	requireShell(t)
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "interrupted.zip")

	// Agent completes step 1 ("plan") then crashes with exit 9 before finishing.
	crashingAgent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "exit|9")
	res := runZygSplit(t, nil, "record", "--agent", crashingAgent, "--dir", dir, "-o", out)
	if res.code == 0 {
		t.Fatalf("expected non-zero exit when agent crashes mid-run, got 0\nstdout: %s\nstderr: %s", res.stdout, res.stderr)
	}

	// Bundle must still be valid, importable, and contain step 0 ("init") + step 1 ("plan").
	store := vfs.NewMemStore()
	bundle, err := trace.ImportFile(out, store)
	if err != nil {
		t.Fatalf("ImportFile interrupted bundle: %v", err)
	}
	if len(bundle.Recording.Steps) != 2 || bundle.Recording.Steps[1].Name != "plan" {
		t.Fatalf("expected 2 completed steps [init, plan], got %+v", bundle.Recording.Steps)
	}
	if len(bundle.Recording.Effects) != 1 || bundle.Recording.Effects[0].Key != "k1" {
		t.Fatalf("expected 1 recorded effect [k1], got %+v", bundle.Recording.Effects)
	}
}
