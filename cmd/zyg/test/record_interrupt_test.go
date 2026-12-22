package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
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

// TestRecordAgentSIGKILLMidRunExitsNonZero verifies SRS §11.3:
// when a harness client is killed with SIGKILL mid-run, zyg record must still exit non-zero
// while saving a valid bundle of completed steps.
func TestRecordAgentSIGKILLMidRunExitsNonZero(t *testing.T) {
	requireShell(t)
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "sigkilled.zip")

	// Agent completes step 1 ("plan") then kills itself with SIGKILL.
	agent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan") + "; kill -9 $$"
	res := runZygSplit(t, nil, "record", "--agent", agent, "--dir", dir, "-o", out)
	if res.code == 0 {
		t.Fatalf("expected non-zero exit when agent is SIGKILL'd mid-run, got 0\nstdout: %s\nstderr: %s", res.stdout, res.stderr)
	}

	store := vfs.NewMemStore()
	bundle, err := trace.ImportFile(out, store)
	if err != nil {
		t.Fatalf("ImportFile SIGKILL'd bundle: %v", err)
	}
	if len(bundle.Recording.Steps) != 2 || bundle.Recording.Steps[1].Name != "plan" {
		t.Fatalf("expected 2 completed steps [init, plan], got %+v", bundle.Recording.Steps)
	}
}

func TestRecordSIGINTPreservesCompletedSteps(t *testing.T) {
	requireShell(t)
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "sigint.zip")
	marker := filepath.Join(t.TempDir(), "step1.done")

	// Agent completes step 1 ("plan"), signals readiness via marker file, then sleeps waiting for SIGINT.
	agent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan") + "; touch " + marker + "; sleep 30"
	cmd := exec.CommandContext(context.Background(), zygBinary, "record", "--agent", agent, "--dir", dir, "-o", out) //nolint:gosec
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start zyg record: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(marker); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("timed out waiting for agent step 1 marker (stderr=%s)", stderr.String())
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal SIGINT: %v", err)
	}
	err := cmd.Wait()
	if err == nil {
		t.Fatalf("expected non-zero exit on SIGINT, got 0 (stdout=%s)", stdout.String())
	}
	if strings.Contains(stdout.String(), "Successfully recorded") {
		t.Fatalf("must not print success banner on non-zero exit, got stdout: %s", stdout.String())
	}

	store := vfs.NewMemStore()
	bundle, err := trace.ImportFile(out, store)
	if err != nil {
		t.Fatalf("ImportFile SIGINT'd bundle: %v (stderr=%s)", err, stderr.String())
	}
	if len(bundle.Recording.Steps) != 2 || bundle.Recording.Steps[1].Name != "plan" {
		t.Fatalf("expected 2 completed steps [init, plan], got %+v", bundle.Recording.Steps)
	}
}

func TestVerifyJSON_SingleBundleAndEarlyFail(t *testing.T) {
	s := vfs.NewMemStore()
	rec := trace.Record(s)
	rec.Step("init")
	bundlePath := filepath.Join(t.TempDir(), "ok.zip")
	if err := trace.ExportFile(bundlePath, s, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	// Single-bundle verify --json
	res := runZygSplit(t, nil, "verify", bundlePath, "--json")
	if res.code != 0 {
		t.Fatalf("verify --json exit=%d stderr=%s", res.code, res.stderr)
	}
	var single map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.stdout)), &single); err != nil {
		t.Fatalf("single-bundle verify --json not valid JSON: %v (stdout=%q)", err, res.stdout)
	}
	if single["valid"] != true {
		t.Fatalf("expected valid=true, got %+v", single)
	}

	// Early-fail corpus verify --json (missing --agent)
	res2 := runZygSplit(t, nil, "verify", "--corpus", t.TempDir(), "--json")
	if res2.code != 3 {
		t.Fatalf("earlyFail exit=%d, want 3", res2.code)
	}
	var early map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(res2.stdout)), &early); err != nil {
		t.Fatalf("earlyFail verify --json not valid JSON: %v (stdout=%q)", err, res2.stdout)
	}
	if early["exit_code"] != float64(3) || early["error"] == "" {
		t.Fatalf("unexpected earlyFail JSON: %+v", early)
	}

	// Unknown CLI flag must exit 3 (not 1, which is reserved for divergence).
	res3 := runZygSplit(t, nil, "replay", "--no-such-flag")
	if res3.code != 3 {
		t.Fatalf("unknown flag exit=%d, want 3", res3.code)
	}
}

func TestCLIMaterialiseConfinementRecordAndReplay(t *testing.T) {
	requireShell(t)
	dir := t.TempDir()
	outside := t.TempDir()
	outBundle := filepath.Join(t.TempDir(), "mat.zip")

	// 1. In-root materialise during zyg record succeeds.
	inRootAgent := `printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":2,"method":"fs.write","params":{"path":"m.txt","data":"b2s="}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":3,"method":"materialise","params":{"dir":"sub"}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":4,"method":"step","params":{"name":"s1"}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":5,"method":"done","params":{}}' && read -r _`
	res := runZygSplit(t, nil, "record", "--agent", inRootAgent, "--dir", dir, "-o", outBundle)
	if res.code != 0 {
		t.Fatalf("in-root record exit=%d stderr=%s", res.code, res.stderr)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "sub", "m.txt")); err != nil || string(b) != "ok" { //nolint:gosec // test reads materialized file inside t.TempDir()
		t.Fatalf("in-root materialised file = (%q, %v), want (ok, nil)", b, err)
	}

	// 2. Out-of-root materialise during zyg record fails closed (exit 3) and writes nothing outside.
	escapeAgent := `printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":2,"method":"fs.write","params":{"path":"m.txt","data":"b2s="}}' && read -r _ && ` +
		`printf '%s\n' '{"jsonrpc":"2.0","id":3,"method":"materialise","params":{"dir":"` + outside + `"}}' && read -r _`
	resEsc := runZygSplit(t, nil, "record", "--agent", escapeAgent, "--dir", dir, "-o", filepath.Join(t.TempDir(), "esc.zip"))
	if resEsc.code != 3 {
		t.Fatalf("out-of-root record exit=%d, want 3 (stderr=%s)", resEsc.code, resEsc.stderr)
	}
	if _, err := os.Stat(filepath.Join(outside, "m.txt")); err == nil {
		t.Fatalf("out-of-root materialise wrote file to %s", outside)
	}

	// 3. Replay rejects materialise fail-closed (exit 3) because pure replay has no host materialise root.
	resRep := runZygSplit(t, nil, "replay", outBundle, "--agent", inRootAgent)
	if resRep.code != 3 {
		t.Fatalf("replay with materialise exit=%d, want 3 (stderr=%s)", resRep.code, resRep.stderr)
	}
}
