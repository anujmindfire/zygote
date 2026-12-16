package main

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfire-test/zygote/journal"
	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
)

func execCLI(args ...string) (code int, stdout, stderr string) {
	var outBuf, errBuf bytes.Buffer
	code = execute(args, &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func writeUnitTestBundle(t *testing.T, path string, opts ...trace.ExportOption) {
	t.Helper()
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "unit-test-agent")
	r.Step("init")
	if err := r.World().WriteFile("a.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Recorder().Record("model", "prompt-1", func() ([]byte, error) {
		return []byte("response-1"), nil
	}); err != nil {
		t.Fatal(err)
	}
	r.Step("write-a")
	if err := r.World().WriteFile("a.txt", []byte("hello-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.World().WriteFile("b.txt", []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Step("update-ab")
	if err := trace.ExportFile(path, store, r.Recording(), opts...); err != nil {
		t.Fatal(err)
	}
}

func TestUnit_InspectCommand(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "run.zip")
	writeUnitTestBundle(t, bundle)

	code, out, errOut := execCLI("inspect", bundle)
	if code != 0 || !strings.Contains(out, "Signature: none") {
		t.Fatalf("inspect default: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = execCLI("inspect", bundle, "--meta", "--effects")
	if code != 0 || !strings.Contains(out, "unit-test-agent") || !strings.Contains(out, "prompt-1") {
		t.Fatalf("inspect --meta --effects: code=%d out=%q err=%q", code, out, errOut)
	}

	code, _, errOut = execCLI("inspect", filepath.Join(dir, "missing.zip"))
	if code != 2 || !strings.Contains(errOut, "Error:") {
		t.Fatalf("inspect missing: code=%d err=%q", code, errOut)
	}

	// Signed bundle verification
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pubPath := filepath.Join(dir, "pub.key")
	if err := os.WriteFile(pubPath, pub, 0o600); err != nil {
		t.Fatal(err)
	}
	signed := filepath.Join(dir, "signed.zip")
	writeUnitTestBundle(t, signed, trace.WithSigningKey(priv))

	code, out, errOut = execCLI("inspect", signed)
	if code != 0 || !strings.Contains(out, "Signature: present (unverified)") {
		t.Fatalf("inspect signed unverified: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = execCLI("inspect", signed, "--verify-key", pubPath)
	if code != 0 || !strings.Contains(out, "Signature: valid") {
		t.Fatalf("inspect signed verified: code=%d out=%q err=%q", code, out, errOut)
	}

	code, _, _ = execCLI("inspect", signed, "--verify-key", filepath.Join(dir, "no-such-key.pub"))
	if code != 2 {
		t.Fatalf("inspect bad key path: code=%d, want 2", code)
	}
}

func TestUnit_StepsCommand(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "nested.zip")
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")
	parent := 0
	r.StepWithParent("child-1", "worker-1", &parent)
	r.StepWithParent("child-2", "worker-2", &parent)
	if err := trace.ExportFile(bundle, store, r.Recording()); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := execCLI("steps", bundle)
	if code != 0 {
		t.Fatalf("steps failed: code=%d err=%q", code, errOut)
	}
	for _, want := range []string{"STEP", "init", "child-1", "child-2", "[worker-1]", "[worker-2]"} {
		if !strings.Contains(out, want) {
			t.Errorf("steps output missing %q:\n%s", want, out)
		}
	}

	code, _, _ = execCLI("steps", filepath.Join(dir, "missing.zip"))
	if code != 2 {
		t.Fatalf("steps missing: code=%d, want 2", code)
	}
}

func TestUnit_DiffCommand(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "run.zip")
	writeUnitTestBundle(t, bundle)

	code, out, errOut := execCLI("diff", bundle, "1", "2")
	if code != 0 || !strings.Contains(out, "[MODIFIED] a.txt") || !strings.Contains(out, "[ADDED]    b.txt") {
		t.Fatalf("diff 1->2: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = execCLI("diff", bundle, "1", "1")
	if code != 0 || !strings.Contains(out, "No files changed.") {
		t.Fatalf("diff 1->1: code=%d out=%q err=%q", code, out, errOut)
	}

	if code, _, _ = execCLI("diff", bundle, "bad", "1"); code != 3 {
		t.Fatalf("diff bad stepA: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("diff", bundle, "1", "bad"); code != 3 {
		t.Fatalf("diff bad stepB: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("diff", bundle, "0", "99"); code != 3 {
		t.Fatalf("diff out of range: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("diff", filepath.Join(dir, "missing.zip"), "0", "1"); code != 2 {
		t.Fatalf("diff missing bundle: code=%d, want 2", code)
	}
}

func TestUnit_ForkCommand(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "run.zip")
	writeUnitTestBundle(t, bundle)

	target := filepath.Join(dir, "materialized")
	code, out, errOut := execCLI("fork", bundle, "2", "--into", target)
	if code != 0 || !strings.Contains(out, "Successfully materialised step 2") {
		t.Fatalf("fork: code=%d out=%q err=%q", code, out, errOut)
	}
	data, err := os.ReadFile(filepath.Join(target, "a.txt")) //nolint:gosec // test reads file materialized in t.TempDir()
	if err != nil || string(data) != "hello-v2" {
		t.Fatalf("forked a.txt = %q, err=%v", string(data), err)
	}

	if code, _, _ = execCLI("fork", bundle, "1"); code != 3 {
		t.Fatalf("fork missing --into: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("fork", bundle, "notanint", "--into", target); code != 3 {
		t.Fatalf("fork bad step: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("fork", bundle, "99", "--into", target); code != 3 {
		t.Fatalf("fork out of range: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("fork", filepath.Join(dir, "missing.zip"), "0", "--into", target); code != 2 {
		t.Fatalf("fork missing bundle: code=%d, want 2", code)
	}
}

func TestUnit_GCCommand(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store")
	store, err := vfs.NewDiskStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	w := vfs.NewWorld(store)
	if err := w.WriteFile("keep.txt", []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := w.Snapshot()
	snapHex := hex.EncodeToString(snap.Root[:])
	if _, err := store.Put([]byte("orphan-data")); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := execCLI("gc", "--store", storePath, "--keep", snapHex, "--dry-run", "--grace-period", "0s")
	if code != 0 || !strings.Contains(out, "[dry-run] Garbage collection summary:") {
		t.Fatalf("gc dry-run: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = execCLI("gc", "--store", storePath, "--keep", snapHex, "--grace-period", "0s")
	if code != 0 || !strings.Contains(out, "Garbage collection complete:") {
		t.Fatalf("gc real: code=%d out=%q err=%q", code, out, errOut)
	}

	if code, _, _ = execCLI("gc", "--store", storePath, "--keep", "not-hex"); code != 3 {
		t.Fatalf("gc invalid hash: code=%d, want 3", code)
	}
}

func TestUnit_RedactMergeSplitCommands(t *testing.T) {
	dir := t.TempDir()
	b1 := filepath.Join(dir, "run1.zip")
	b2 := filepath.Join(dir, "run2.zip")
	writeUnitTestBundle(t, b1)
	writeUnitTestBundle(t, b2)

	policy := filepath.Join(dir, "redact.yaml")
	if err := os.WriteFile(policy, []byte("rules: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	redacted := filepath.Join(dir, "clean.zip")
	code, out, errOut := execCLI("redact", b1, "--policy", policy, "-o", redacted, "--compress")
	if code != 0 || !strings.Contains(out, "Successfully redacted") {
		t.Fatalf("redact: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, _ = execCLI("redact", b1, "--policy", policy, "-o", redacted, "--sign"); code != 3 {
		t.Fatalf("redact --sign without --key: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("redact", filepath.Join(dir, "missing.zip"), "--policy", policy, "-o", redacted); code != 2 {
		t.Fatalf("redact missing: code=%d, want 2", code)
	}

	// Merge and split
	archive := filepath.Join(dir, "merged.zip")
	if code, _, _ = execCLI("merge", b1, b2); code != 3 {
		t.Fatalf("merge without --out: code=%d, want 3", code)
	}
	code, out, errOut = execCLI("merge", "-o", archive, b1, b2)
	if code != 0 || !strings.Contains(out, "merged 2 runs") {
		t.Fatalf("merge: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, _ = execCLI("merge", "-o", archive, b1, b2); code != 3 {
		t.Fatalf("merge existing without --force: code=%d, want 3", code)
	}
	if code, _, errOut = execCLI("merge", "-o", archive, "--force", b1, b2); code != 0 {
		t.Fatalf("merge --force: code=%d err=%q", code, errOut)
	}

	splitDir := filepath.Join(dir, "split-out")
	if code, _, _ = execCLI("split", archive); code != 3 {
		t.Fatalf("split without --out: code=%d, want 3", code)
	}
	code, out, errOut = execCLI("split", archive, "-o", splitDir)
	if code != 0 || !strings.Contains(out, "split 2 runs") {
		t.Fatalf("split: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestUnit_VerifyAndReplayValidation(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "run.zip")
	writeUnitTestBundle(t, bundle)

	// Single-bundle verify
	code, out, errOut := execCLI("verify", bundle)
	if code != 0 || !strings.Contains(out, "Bundle integrity valid") {
		t.Fatalf("verify single: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, _ = execCLI("verify", filepath.Join(dir, "missing.zip")); code != 2 {
		t.Fatalf("verify missing: code=%d, want 2", code)
	}

	// Corpus verify validation errors
	if code, _, _ = execCLI("verify"); code != 3 {
		t.Fatalf("verify no flags: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("verify", "--agent", "true"); code != 3 {
		t.Fatalf("verify missing corpus: code=%d, want 3", code)
	}
	if code, _, _ = execCLI("verify", "--agent", "true", "--corpus", dir, "--approve", "run.zip"); code != 3 {
		t.Fatalf("verify approve without reason: code=%d, want 3", code)
	}
	emptyDir := filepath.Join(dir, "empty")
	if err := os.MkdirAll(emptyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if code, _, _ = execCLI("verify", "--agent", "true", "--corpus", emptyDir); code != 2 {
		t.Fatalf("verify empty corpus: code=%d, want 2", code)
	}
	if code, _, _ = execCLI("verify", "--agent", "true", "--corpus", dir, "--workers", "0"); code != 3 {
		t.Fatalf("verify workers=0: code=%d, want 3", code)
	}

	// Replay validation errors (text and JSON)
	if code, _, _ = execCLI("replay", bundle); code != 3 {
		t.Fatalf("replay missing --agent: code=%d, want 3", code)
	}
	code, out, _ = execCLI("replay", bundle, "--agent", "true", "--until", "1", "--json")
	if code != 2 {
		t.Fatalf("replay --until without --continue-live: code=%d, want 2", code)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(out), &payload); err != nil || payload["status"] != "error" {
		t.Fatalf("expected JSON error output, got %q (err=%v)", out, err)
	}
	if code, _, _ = execCLI("replay", bundle, "--agent", "true", "--continue-live", "--substitute", "0=x", "--json"); code != 2 {
		t.Fatalf("replay --substitute + --continue-live: code=%d, want 2", code)
	}
	if code, _, _ = execCLI("replay", bundle, "--agent", "true", "--substitute", "badformat", "--json"); code != 2 {
		t.Fatalf("replay bad --substitute: code=%d, want 2", code)
	}
	if code, _, _ = execCLI("replay", bundle, "--agent", "true", "--substitute", "-1=file", "--json"); code != 2 {
		t.Fatalf("replay negative seq: code=%d, want 2", code)
	}
	if code, _, _ = execCLI("replay", bundle, "--agent", "true", "--substitute", "0="+filepath.Join(dir, "nope"), "--json"); code != 2 {
		t.Fatalf("replay missing subst file: code=%d, want 2", code)
	}

	// Record validation
	if code, _, _ = execCLI("record"); code != 3 {
		t.Fatalf("record missing --agent: code=%d, want 3", code)
	}

	// printReplayOutcome unit coverage
	var outBuf, errBuf bytes.Buffer
	app := &cliApp{stdout: &outBuf, stderr: &errBuf}
	if c := app.printReplayOutcome(true, replayOutcome{Verdict: verdictMatch}, &substitutionOutput{Seq: 0, Bytes: 3}, "f.txt"); c != 0 {
		t.Fatalf("match json code = %d, want 0", c)
	}
	if c := app.printReplayOutcome(false, replayOutcome{
		Verdict:    verdictDiverged,
		Divergence: &journal.DivergenceError{Class: journal.ClassEffectMismatch, Step: 1, Message: "oops"},
	}, &substitutionOutput{Seq: 0, Bytes: 3}, "f.txt"); c != 1 {
		t.Fatalf("diverged text code = %d, want 1", c)
	}
	if c := app.printReplayOutcome(true, replayOutcome{
		Verdict: verdictInvalid,
		Stage:   stageImport,
		Err:     errors.New("bad zip"),
	}, nil, ""); c != 2 {
		t.Fatalf("invalid json code = %d, want 2", c)
	}
}

func TestUnit_RecordedStepNameNested(t *testing.T) {
	steps := []trace.Step{
		{
			N:    0,
			Name: "init",
			Children: []trace.Step{
				{
					N:    1,
					Name: "child-1",
					Children: []trace.Step{
						{N: 2, Name: "grandchild-2"},
					},
				},
			},
		},
	}
	if got := recordedStepName(steps, 2); got != "grandchild-2" {
		t.Fatalf("recordedStepName(2) = %q, want %q", got, "grandchild-2")
	}
	if got := recordedStepName(steps, 0); got != "" {
		t.Fatalf("recordedStepName(0) = %q, want empty", got)
	}
}

func TestUnit_VersionAndReplayJSONErrors(t *testing.T) {
	code, out, errOut := execCLI("--version")
	if code != 0 || !strings.Contains(out, "zyg version") {
		t.Fatalf("--version: code=%d out=%q err=%q", code, out, errOut)
	}

	// Missing --agent with --json must emit JSON error, not plain text.
	dir := t.TempDir()
	bundle := filepath.Join(dir, "run.zip")
	writeUnitTestBundle(t, bundle)
	code, out, _ = execCLI("replay", bundle, "--json")
	if code != 3 {
		t.Fatalf("replay missing --agent --json: code=%d, want 3", code)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(out), &payload); err != nil || payload["status"] != "error" || !strings.Contains(payload["message"], "--agent") {
		t.Fatalf("expected JSON error for missing --agent, got %q (err=%v)", out, err)
	}

	// Pipe, start, and timeout stages must all emit valid JSON error objects in JSON mode.
	for _, tc := range []struct {
		name  string
		stage replayStage
	}{
		{"pipe", stagePipe},
		{"start", stageStart},
		{"timeout", stageTimeout},
	} {
		var outBuf, errBuf bytes.Buffer
		app := &cliApp{stdout: &outBuf, stderr: &errBuf}
		c := app.printReplayOutcome(true, replayOutcome{
			Verdict: verdictError,
			Stage:   tc.stage,
			Err:     errors.New("boom"),
		}, nil, "")
		if c != 3 {
			t.Fatalf("%s: code=%d, want 3", tc.name, c)
		}
		var m map[string]string
		if err := json.Unmarshal(outBuf.Bytes(), &m); err != nil || m["status"] != "error" || m["message"] == "" {
			t.Fatalf("%s: expected JSON error, got stdout=%q stderr=%q (err=%v)", tc.name, outBuf.String(), errBuf.String(), err)
		}
	}
}

func TestUnit_VerifyRejectsEmptyZip(t *testing.T) {
	dir := t.TempDir()
	emptyZip := filepath.Join(dir, "empty.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := os.WriteFile(emptyZip, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write empty zip: %v", err)
	}

	code, _, stderr := execCLI("verify", emptyZip)
	if code != 2 {
		t.Fatalf("zyg verify empty.zip: code=%d, want 2 (stderr=%q)", code, stderr)
	}
}
