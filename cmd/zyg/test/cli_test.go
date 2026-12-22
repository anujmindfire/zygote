package cli_test

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func buildZygBinary(t *testing.T) string {
	t.Helper()
	return zygBinary
}

func TestCLISigningAndVerification(t *testing.T) {
	zyg := buildZygBinary(t)
	tmpDir := t.TempDir()

	// 1. Generate keys
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}

	pubKeyPath := filepath.Join(tmpDir, "agent.pub")
	privKeyPath := filepath.Join(tmpDir, "agent.key")
	if err := os.WriteFile(pubKeyPath, pub, 0600); err != nil {
		t.Fatalf("writing pub key: %v", err)
	}
	if err := os.WriteFile(privKeyPath, priv, 0600); err != nil {
		t.Fatalf("writing priv key: %v", err)
	}

	// 2. Create a test bundle to work with
	bundlePath := filepath.Join(tmpDir, "unsigned.zip")
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "cli-test-agent")
	r.Step("init")
	if err := r.World().WriteFile("main.go", []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	r.Step("step1")
	rec := r.Recording()
	if err := trace.ExportFile(bundlePath, store, rec); err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}

	// 3. Test `zyg redact --sign --key` creates a signed bundle
	signedBundlePath := filepath.Join(tmpDir, "signed.zip")
	// create an empty redact.yaml
	policyPath := filepath.Join(tmpDir, "redact.yaml")
	if err := os.WriteFile(policyPath, []byte("rules: []\n"), 0600); err != nil {
		t.Fatalf("writing redact policy: %v", err)
	}

	redactCmd := exec.CommandContext(t.Context(), zyg, "redact", bundlePath, "--policy", policyPath, "--out", signedBundlePath, "--sign", "--key", privKeyPath) //nolint:gosec // test executes locally built zyg binary
	if out, err := redactCmd.CombinedOutput(); err != nil {
		t.Fatalf("zyg redact failed: %v\noutput: %s", err, string(out))
	}

	// 4. Test `zyg inspect` on signed bundle
	// 4a. Inspect without verify key
	inspectCmd1 := exec.CommandContext(t.Context(), zyg, "inspect", signedBundlePath) //nolint:gosec // test executes locally built zyg binary
	out, err := inspectCmd1.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg inspect failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("Signature: present (unverified)")) {
		t.Fatalf("expected 'Signature: present (unverified)', got: %s", string(out))
	}

	// 4b. Inspect with valid verify key
	inspectCmd2 := exec.CommandContext(t.Context(), zyg, "inspect", signedBundlePath, "--verify-key", pubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = inspectCmd2.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg inspect with valid key failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("Signature: valid")) {
		t.Fatalf("expected 'Signature: valid', got: %s", string(out))
	}

	// 4c. Inspect with wrong verify key (generate another keypair)
	wrongPub, _, _ := trace.GenerateKeyPair()
	wrongPubKeyPath := filepath.Join(tmpDir, "wrong.pub")
	if err := os.WriteFile(wrongPubKeyPath, wrongPub, 0600); err != nil {
		t.Fatalf("writing wrong pub key: %v", err)
	}

	inspectCmd3 := exec.CommandContext(t.Context(), zyg, "inspect", signedBundlePath, "--verify-key", wrongPubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = inspectCmd3.CombinedOutput()
	if err == nil {
		t.Fatalf("expected zyg inspect with wrong key to fail, but it succeeded: %s", string(out))
	}
	if inspectCmd3.ProcessState.ExitCode() != 2 {
		t.Fatalf("expected exit code 2, got %d", inspectCmd3.ProcessState.ExitCode())
	}

	// 5. Test `zyg verify`
	// 5a. Verify with valid key
	verifyCmd1 := exec.CommandContext(t.Context(), zyg, "verify", signedBundlePath, "--verify-key", pubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = verifyCmd1.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg verify with valid key failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("Bundle verified successfully")) {
		t.Fatalf("expected success message, got: %s", string(out))
	}

	// 5b. Verify with wrong key
	verifyCmd2 := exec.CommandContext(t.Context(), zyg, "verify", signedBundlePath, "--verify-key", wrongPubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = verifyCmd2.CombinedOutput()
	if err == nil {
		t.Fatalf("expected zyg verify with wrong key to fail, but it succeeded: %s", string(out))
	}
	if verifyCmd2.ProcessState.ExitCode() != 2 {
		t.Fatalf("expected exit code 2, got %d", verifyCmd2.ProcessState.ExitCode())
	}

	// 5c. Verify unsigned bundle with verify-key -> should fail with exit code 2
	verifyCmd3 := exec.CommandContext(t.Context(), zyg, "verify", bundlePath, "--verify-key", pubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = verifyCmd3.CombinedOutput()
	if err == nil {
		t.Fatalf("expected zyg verify unsigned bundle with key to fail, but it succeeded: %s", string(out))
	}
	if verifyCmd3.ProcessState.ExitCode() != 2 {
		t.Fatalf("expected exit code 2, got %d", verifyCmd3.ProcessState.ExitCode())
	}

	// 5d. Tampered bundle
	tamperedSignedBundle := filepath.Join(tmpDir, "tampered_signed.zip")
	tamperZip(t, signedBundlePath, tamperedSignedBundle, "trace.json", func(b []byte) []byte {
		return bytes.Replace(b, []byte("cli-test-agent"), []byte("hacker-agent"), 1)
	})

	verifyCmd4 := exec.CommandContext(t.Context(), zyg, "verify", tamperedSignedBundle, "--verify-key", pubKeyPath) //nolint:gosec // test executes locally built zyg binary
	out, err = verifyCmd4.CombinedOutput()
	if err == nil {
		t.Fatalf("expected zyg verify on tampered bundle to fail, but it succeeded: %s", string(out))
	}
	if verifyCmd4.ProcessState.ExitCode() != 2 {
		t.Fatalf("expected exit code 2, got %d", verifyCmd4.ProcessState.ExitCode())
	}
}

func tamperZip(t *testing.T, src, dst, targetEntry string, mutate func([]byte) []byte) {
	t.Helper()
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatalf("open src zip: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("close src zip: %v", err)
		}
	}()

	out, err := os.Create(dst) //nolint:gosec // test writes tampered zip to t.TempDir()
	if err != nil {
		t.Fatalf("create dst zip: %v", err)
	}
	defer func() {
		if err := out.Close(); err != nil {
			t.Errorf("close dst zip: %v", err)
		}
	}()

	zw := zip.NewWriter(out)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		if cerr := rc.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}

		if f.Name == targetEntry {
			data = mutate(data)
		}

		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatalf("create entry %s in dst: %v", f.Name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write entry %s in dst: %v", f.Name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close dst zip: %v", err)
	}
}

func TestCLIGarbageCollection(t *testing.T) {
	zyg := buildZygBinary(t)
	tmpDir := t.TempDir()
	storePath := filepath.Join(tmpDir, "store")

	store, err := vfs.NewDiskStore(storePath)
	if err != nil {
		t.Fatalf("NewDiskStore failed: %v", err)
	}

	world := vfs.NewWorld(store)
	if err := world.WriteFile("active.txt", []byte("active content"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	snap := world.Snapshot()
	snapHex := hex.EncodeToString(snap.Root[:])

	// Put an orphan blob
	orphanHash, err := store.Put([]byte("unreferenced orphan blob"))
	if err != nil {
		t.Fatalf("Put orphan failed: %v", err)
	}

	// 1. Test zyg gc --dry-run
	cmdDry := exec.CommandContext(t.Context(), zyg, "gc", "--store", storePath, "--keep", snapHex, "--dry-run", "--grace-period", "0s") //nolint:gosec // test executes locally built zyg binary
	out, err := cmdDry.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg gc --dry-run failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("[dry-run] Garbage collection summary:")) {
		t.Fatalf("expected dry-run header, got: %s", string(out))
	}
	// Verify orphan still exists
	if _, ok := store.Get(orphanHash); !ok {
		t.Fatalf("dry-run should not delete objects")
	}

	// 2. Test zyg gc invalid keep hash -> exit code 3
	cmdBad := exec.CommandContext(t.Context(), zyg, "gc", "--store", storePath, "--keep", "invalid-hash") //nolint:gosec // test executes locally built zyg binary
	out, err = cmdBad.CombinedOutput()
	if err == nil {
		t.Fatalf("expected error on invalid keep hash, got success: %s", string(out))
	}
	if cmdBad.ProcessState.ExitCode() != 3 {
		t.Fatalf("expected exit code 3, got %d", cmdBad.ProcessState.ExitCode())
	}

	// 3. Test zyg gc real run
	cmdReal := exec.CommandContext(t.Context(), zyg, "gc", "--store", storePath, "--keep", snapHex, "--grace-period", "0s") //nolint:gosec // test executes locally built zyg binary
	out, err = cmdReal.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg gc real failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("Garbage collection complete:")) {
		t.Fatalf("expected completion message, got: %s", string(out))
	}

	// Verify orphan was pruned
	if _, ok := store.Get(orphanHash); ok {
		t.Fatalf("orphan blob should have been pruned")
	}

	// Verify active snapshot is still valid
	if err := vfs.Verify(t.Context(), store, snap); err != nil {
		t.Fatalf("active snapshot failed verification after GC: %v", err)
	}
}

func TestCLIZstdCompression(t *testing.T) {
	zyg := buildZygBinary(t)
	tmpDir := t.TempDir()

	// 1. Create an uncompressed bundle
	bundlePath := filepath.Join(tmpDir, "uncompressed.zip")
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "zstd-cli-agent")
	r.Step("init")
	largeData := bytes.Repeat([]byte("line of code in a large repository file\n"), 150)
	if err := r.World().WriteFile("main.go", largeData, 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	r.Step("step1")
	rec := r.Recording()
	if err := trace.ExportFile(bundlePath, store, rec); err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}

	// 2. Redact with --compress flag
	compressedBundle := filepath.Join(tmpDir, "compressed.zip")
	policyPath := filepath.Join(tmpDir, "redact.yaml")
	if err := os.WriteFile(policyPath, []byte("rules: []\n"), 0600); err != nil {
		t.Fatalf("writing policy: %v", err)
	}

	cmdRedact := exec.CommandContext(t.Context(), zyg, "redact", bundlePath, "--policy", policyPath, "--out", compressedBundle, "--compress") //nolint:gosec // test executes locally built zyg binary
	out, err := cmdRedact.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg redact --compress failed: %v\noutput: %s", err, string(out))
	}

	// 3. Inspect compressed bundle via zyg inspect
	cmdInspect := exec.CommandContext(t.Context(), zyg, "inspect", compressedBundle, "--meta") //nolint:gosec // test executes locally built zyg binary
	out, err = cmdInspect.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg inspect failed on compressed bundle: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("zstd-cli-agent")) {
		t.Fatalf("expected metadata to be read from compressed bundle, got: %s", string(out))
	}

	// 4. Verify compressed bundle via zyg verify
	cmdVerify := exec.CommandContext(t.Context(), zyg, "verify", compressedBundle) //nolint:gosec // test executes locally built zyg binary
	out, err = cmdVerify.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg verify failed on compressed bundle: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("Bundle integrity valid")) {
		t.Fatalf("expected bundle integrity valid, got: %s", string(out))
	}
}

func TestCLINestedStepsTree(t *testing.T) {
	zyg := buildZygBinary(t)
	tmpDir := t.TempDir()

	bundlePath := filepath.Join(tmpDir, "nested.zip")
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "tree-agent")

	r.Step("init") // N: 0
	parentID := 1
	r.Step("plan_workflow")                                        // N: 1
	r.StepWithParent("fetch_data", "sub-worker-1", &parentID)      // N: 2, child of 1
	r.StepWithParent("process_records", "sub-worker-2", &parentID) // N: 3, child of 1
	r.Step("finalize_output")                                      // N: 4

	rec := r.Recording()
	if err := trace.ExportFile(bundlePath, store, rec); err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}

	cmd := exec.CommandContext(t.Context(), zyg, "steps", bundlePath) //nolint:gosec // test executes locally built zyg binary
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg steps failed: %v\noutput: %s", err, string(out))
	}

	outStr := string(out)
	if !bytes.Contains(out, []byte("init")) || !bytes.Contains(out, []byte("plan_workflow")) {
		t.Fatalf("missing top-level steps in output: %s", outStr)
	}

	// Verify tree-view indentation and branch connectors for nested sub-steps
	if !bytes.Contains(out, []byte("├── fetch_data")) {
		t.Errorf("expected branch connector '├── fetch_data' in tree output, got:\n%s", outStr)
	}
	if !bytes.Contains(out, []byte("└── process_records")) {
		t.Errorf("expected leaf branch connector '└── process_records' in tree output, got:\n%s", outStr)
	}
	if !bytes.Contains(out, []byte("[sub-worker-1]")) || !bytes.Contains(out, []byte("[sub-worker-2]")) {
		t.Errorf("expected actor attribution in output, got:\n%s", outStr)
	}
}

func TestCLIWhatIfReplay(t *testing.T) {
	zyg := buildZygBinary(t)
	tmpDir := t.TempDir()

	// 1. Create a bundle with 2 steps and 1 effect:
	// Step 0: init
	// Effect 0: op "model", key "greeting", value "Hello, original!"
	// Step 1: finish
	bundlePath := filepath.Join(tmpDir, "whatif_cli.zip")
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "whatif-cli-agent")
	r.Step("init")
	_, err := r.Recorder().Record("model", "greeting", func() ([]byte, error) {
		return []byte("Hello, original!"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Recorder().Record("tool:find", "k1", func() ([]byte, error) {
		return []byte("file.txt"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Step("finish")
	rec := r.Recording()
	if err := trace.ExportFile(bundlePath, store, rec); err != nil {
		t.Fatal(err)
	}

	bundleBytesBefore, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}

	// 2. Create the agent script:
	// Reads effect greeting.
	// If value is "Hello, substituted!", diverges by asking for op "tool:bash"
	// If value is "Hello, original!", requests recorded effect 1 and sends step "finish".
	agentScriptPath := filepath.Join(tmpDir, "agent.py")
	agentScript := `import sys, json, base64

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def recv():
    line = sys.stdin.readline()
    if not line:
        return {}
    return json.loads(line)

send({"jsonrpc": "2.0", "id": 1, "method": "handshake", "params": {"version": 1}})
_ = recv()

send({"jsonrpc": "2.0", "id": 2, "method": "effect", "params": {"op": "model", "key": "greeting"}})
res = recv()
val = base64.b64decode(res.get("result", {}).get("value", "")).decode("utf-8")

if "substituted" in val:
    send({"jsonrpc": "2.0", "id": 3, "method": "effect", "params": {"op": "tool:bash", "key": "unexpected"}})
    _ = recv()
else:
    send({"jsonrpc": "2.0", "id": 3, "method": "effect", "params": {"op": "tool:find", "key": "k1"}})
    _ = recv()
    send({"jsonrpc": "2.0", "id": 4, "method": "step", "params": {"name": "finish"}})
    _ = recv()
`
	if err := os.WriteFile(agentScriptPath, []byte(agentScript), 0600); err != nil {
		t.Fatal(err)
	}

	substFilePath := filepath.Join(tmpDir, "subst.txt")
	if err := os.WriteFile(substFilePath, []byte("Hello, substituted!"), 0600); err != nil {
		t.Fatal(err)
	}

	// A. Normal replay without substitution -> Match
	cmdMatch := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--json") //nolint:gosec // test executes locally built zyg binary
	outMatch, err := cmdMatch.CombinedOutput()
	if err != nil {
		t.Fatalf("zyg replay match failed: %v\noutput: %s", err, string(outMatch))
	}
	var matchRes map[string]any
	if err := json.Unmarshal(outMatch, &matchRes); err != nil {
		t.Fatalf("failed to parse match json: %v\noutput: %s", err, string(outMatch))
	}
	if matchRes["status"] != "match" {
		t.Fatalf("expected status 'match', got: %v", matchRes["status"])
	}
	if _, hasSubst := matchRes["substitution"]; hasSubst {
		t.Fatalf("expected substitution field omitted when --substitute not provided, got: %s", string(outMatch))
	}

	// B. Replay with substitution -> Effect divergence at step 1 (--json)
	substFlag := fmt.Sprintf("0=%s", substFilePath)
	cmdSubst := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--substitute", substFlag, "--json") //nolint:gosec // test executes locally built zyg binary
	outSubst, err := cmdSubst.CombinedOutput()
	if err == nil {
		t.Fatalf("expected divergence exit code 1, but got success: %s", string(outSubst))
	}
	if cmdSubst.ProcessState.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %d", cmdSubst.ProcessState.ExitCode())
	}

	var divRes map[string]any
	if err := json.Unmarshal(outSubst, &divRes); err != nil {
		t.Fatalf("failed to parse divergence json: %v\noutput: %s", err, string(outSubst))
	}
	if divRes["status"] != "diverged" {
		t.Fatalf("expected status 'diverged', got: %v", divRes["status"])
	}
	if divRes["class"] != "effect-mismatch" {
		t.Fatalf("expected class 'effect-mismatch', got: %v", divRes["class"])
	}
	substField, ok := divRes["substitution"].(map[string]any)
	if !ok {
		t.Fatalf("expected substitution object in json output, got: %v", divRes["substitution"])
	}
	if int(substField["seq"].(float64)) != 0 || int(substField["bytes"].(float64)) != len("Hello, substituted!") {
		t.Fatalf("unexpected substitution payload: %v", substField)
	}

	// B2. Replay with substitution in human-readable mode (non-JSON)
	cmdSubstText := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--substitute", substFlag) //nolint:gosec // test executes locally built zyg binary
	outSubstText, err := cmdSubstText.CombinedOutput()
	if err == nil || cmdSubstText.ProcessState.ExitCode() != 1 {
		t.Fatalf("expected exit code 1 in text mode, err=%v, out=%s", err, string(outSubstText))
	}
	if !strings.Contains(string(outSubstText), "Substituted effect 0 with") {
		t.Fatalf("expected substitution notice in text output, got: %s", string(outSubstText))
	}
	if !strings.Contains(string(outSubstText), "DIVERGENCE DETECTED [effect-mismatch]") {
		t.Fatalf("expected divergence notice in text output, got: %s", string(outSubstText))
	}

	// B3. Replay with substitution on a signed + Zstandard-compressed bundle (--verify-key + --substitute)
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pubKeyPath := filepath.Join(tmpDir, "whatif.pub")
	if err := os.WriteFile(pubKeyPath, pub, 0600); err != nil {
		t.Fatal(err)
	}
	signedCompressedPath := filepath.Join(tmpDir, "whatif_signed_zstd.zip")
	if err := trace.ExportBundle(signedCompressedPath, store, rec, trace.ExportOptions{
		PrivateKey: priv,
		Compress:   true,
	}); err != nil {
		t.Fatal(err)
	}
	cmdSignedSubst := exec.CommandContext(t.Context(), zyg, "replay", signedCompressedPath, "--agent", "python3 "+agentScriptPath, "--verify-key", pubKeyPath, "--substitute", substFlag, "--json") //nolint:gosec // test executes locally built zyg binary
	outSignedSubst, err := cmdSignedSubst.CombinedOutput()
	if err == nil || cmdSignedSubst.ProcessState.ExitCode() != 1 {
		t.Fatalf("expected divergence exit code 1 on signed+compressed bundle, err=%v, out=%s", err, string(outSignedSubst))
	}
	var signedDivRes map[string]any
	if err := json.Unmarshal(outSignedSubst, &signedDivRes); err != nil {
		t.Fatalf("failed to parse json on signed+compressed bundle: %v\noutput: %s", err, string(outSignedSubst))
	}
	if signedDivRes["status"] != "diverged" || signedDivRes["class"] != "effect-mismatch" {
		t.Fatalf("unexpected result on signed+compressed bundle: %v", signedDivRes)
	}

	// C. Bundle archive must not have been mutated
	bundleBytesAfter, err := os.ReadFile(bundlePath) //nolint:gosec // test reads bundle created in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bundleBytesBefore, bundleBytesAfter) {
		t.Fatal("bundle file was mutated on disk during what-if replay!")
	}

	// D. Validation failures:
	// D1. Non-existent sequence number
	cmdBadSeq := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--substitute", "42="+substFilePath, "--json") //nolint:gosec // test executes locally built zyg binary
	outBadSeq, err := cmdBadSeq.CombinedOutput()
	if err == nil {
		t.Fatal("expected failure on non-existent seq")
	}
	if cmdBadSeq.ProcessState.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 on non-existent seq, got %d", cmdBadSeq.ProcessState.ExitCode())
	}
	if !strings.Contains(string(outBadSeq), "effect sequence 42 not found") {
		t.Fatalf("unexpected error: %s", string(outBadSeq))
	}

	// D2. Malformed substitute flag
	cmdBadFormat := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--substitute", "invalid-format", "--json") //nolint:gosec // test executes locally built zyg binary
	outBadFormat, err := cmdBadFormat.CombinedOutput()
	if err == nil {
		t.Fatal("expected failure on malformed flag")
	}
	if cmdBadFormat.ProcessState.ExitCode() != 3 {
		t.Fatalf("expected exit code 3 on malformed flag, got %d", cmdBadFormat.ProcessState.ExitCode())
	}
	if !strings.Contains(string(outBadFormat), "invalid --substitute format") {
		t.Fatalf("unexpected error message: %s", string(outBadFormat))
	}

	// D3. Missing file
	cmdMissingFile := exec.CommandContext(t.Context(), zyg, "replay", bundlePath, "--agent", "python3 "+agentScriptPath, "--substitute", "0=/nonexistent/path/file.txt", "--json") //nolint:gosec // test executes locally built zyg binary
	outMissingFile, err := cmdMissingFile.CombinedOutput()
	if err == nil {
		t.Fatal("expected failure on missing file")
	}
	if cmdMissingFile.ProcessState.ExitCode() != 3 {
		t.Fatalf("expected exit code 3 on missing file, got %d", cmdMissingFile.ProcessState.ExitCode())
	}
	if !strings.Contains(string(outMissingFile), "error reading substitution file") {
		t.Fatalf("unexpected error message: %s", string(outMissingFile))
	}
}
