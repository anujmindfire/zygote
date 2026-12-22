package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestReplayContinueLiveCLI(t *testing.T) {
	requireShell(t)

	// Record an initial 2-step bundle: step 1 ("plan") with effect k1, step 2 ("act") with effect k2.
	orig := recordFake(t, nil, fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|k2|"+b64Ok, "step|act"))
	origBytes, err := os.ReadFile(orig) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}

	// Agent inspects StepResult.mode: after step "plan" returns "mode":"live", it runs a new live effect & step.
	contAgent := filepath.Join(t.TempDir(), "cont-agent.sh")
	script := `#!/bin/sh
rpc() { printf '%s\n' "$1"; IFS= read -r _line; }
rpc '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}'
rpc '{"jsonrpc":"2.0","id":2,"method":"effect","params":{"op":"model","key":"k1","value":"b2s="}}'
rpc '{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"plan"}}'
case "$_line" in
  *'"mode":"live"'*)
    rpc '{"jsonrpc":"2.0","id":4,"method":"effect","params":{"op":"model","key":"live_k","value":"bGl2ZQ=="}}'
    rpc '{"jsonrpc":"2.0","id":5,"method":"step","params":{"name":"live_act"}}'
    ;;
  *)
    echo "expected mode:live after step 1, got $_line" >&2
    exit 9
    ;;
esac
`
	if err := os.WriteFile(contAgent, []byte(script), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}

	outBundle := filepath.Join(t.TempDir(), "continued.zip")
	res := runZygSplit(t, nil, "replay", orig, "--agent", "sh "+contAgent, "--until", "1", "--continue-live", "-o", outBundle, "--json")
	if res.code != 0 {
		t.Fatalf("continue-live exit %d\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}

	var got continueOutput
	if err := json.Unmarshal([]byte(res.stdout), &got); err != nil {
		t.Fatalf("unmarshal json %q: %v", res.stdout, err)
	}
	if got.Status != "continued" || got.ContinuedFromStep != 1 || got.Steps != 3 {
		t.Fatalf("unexpected continue output: %+v", got)
	}

	// Original bundle must remain untouched on disk.
	afterBytes, err := os.ReadFile(orig) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origBytes, afterBytes) {
		t.Fatal("original bundle was modified")
	}

	// Inspect the new bundle metadata and steps.
	store := vfs.NewMemStore()
	b, err := trace.ImportFile(outBundle, store)
	if err != nil {
		t.Fatalf("ImportFile continued bundle: %v", err)
	}
	if b.Recording.Meta[trace.ContinuedFromBundleMetaKey] != filepath.Base(orig) {
		t.Fatalf("continued_from_bundle = %q, want %q", b.Recording.Meta[trace.ContinuedFromBundleMetaKey], filepath.Base(orig))
	}
	if b.Recording.Meta[trace.ContinuedFromStepMetaKey] != "1" {
		t.Fatalf("continued_from_step = %q, want 1", b.Recording.Meta[trace.ContinuedFromStepMetaKey])
	}
	if len(b.Recording.Steps) != 3 || b.Recording.Steps[2].Name != "live_act" {
		t.Fatalf("unexpected steps: %+v", b.Recording.Steps)
	}

	// Pure replay of the new bundle must succeed cleanly.
	replayNew := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|live_k|bGl2ZQ==", "step|live_act")
	if r := runZygSplit(t, nil, "replay", outBundle, "--agent", replayNew); r.code != 0 {
		t.Fatalf("pure replay of continued bundle failed (exit %d): %s%s", r.code, r.stdout, r.stderr)
	}
}

func TestReplayContinueLiveDivergenceRedactionEncryptionAndValidation(t *testing.T) {
	requireShell(t)
	orig := recordFake(t, nil, fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "step|act"))

	// 1. Divergence before K fails with exit 1 and writes NO output bundle.
	badBeforeK := fakeAgent(t, "effect|model|wrong|"+b64Ok, "step|plan")
	noOut := filepath.Join(t.TempDir(), "should-not-exist.zip")
	res := runZygSplit(t, nil, "replay", orig, "--agent", badBeforeK, "--until", "1", "--continue-live", "-o", noOut)
	if res.code != 1 {
		t.Fatalf("divergence before K exit %d, want 1: %s%s", res.code, res.stdout, res.stderr)
	}
	if _, err := os.Stat(noOut); !os.IsNotExist(err) {
		t.Fatalf("output bundle must not be written on divergence before K")
	}

	// 2. Redaction fail-closed on a leaked secret during live continuation (FR-9.x).
	// Base64 of "AKIAIOSFODNN7EXAMPLE" (matched by embedded gitleaks AWS rule).
	secretAgent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|leak|QUtJQUlPU0ZPRE5ON0VYQU1QTEU=", "step|leaked")
	secretOut := filepath.Join(t.TempDir(), "secret.zip")
	res = runZygSplit(t, nil, "replay", orig, "--agent", secretAgent, "--until", "1", "--continue-live", "-o", secretOut)
	if res.code != 3 || !strings.Contains(res.stderr, "redaction failed") {
		t.Fatalf("expected fail-closed redaction error (exit 3), got exit %d: %s%s", res.code, res.stdout, res.stderr)
	}

	// 3. Encryption opt-in (FR-9.6).
	passFile := filepath.Join(t.TempDir(), "pass.txt")
	if err := os.WriteFile(passFile, []byte("cont-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"ZYG_PASSPHRASE_FILE=" + passFile}
	encOut := filepath.Join(t.TempDir(), "continued-enc.zip")
	liveAgent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|k_live|"+b64Ok, "step|done")
	res = runZygSplit(t, env, "replay", orig, "--agent", liveAgent, "--until", "1", "--continue-live", "-o", encOut, "--encrypt", "--passphrase")
	if res.code != 0 {
		t.Fatalf("encrypted continue-live exit %d: %s%s", res.code, res.stdout, res.stderr)
	}
	// Importing encrypted output without passphrase must fail (exit 2).
	if r := runZygSplit(t, nil, "replay", encOut, "--agent", liveAgent); r.code != 2 {
		t.Fatalf("expected exit 2 without passphrase, got %d", r.code)
	}
	// With passphrase it replays cleanly.
	if r := runZygSplit(t, env, "replay", encOut, "--agent", liveAgent); r.code != 0 {
		t.Fatalf("encrypted replay failed (exit %d): %s%s", r.code, r.stdout, r.stderr)
	}

	// 4. Invalid CLI flag usage fails closed (exit 3 per FR-8.6); out-of-range step against bundle exits 2.
	usageCases := [][]string{
		{"replay", orig, "--agent", liveAgent, "--until", "1"},                                // missing --continue-live
		{"replay", orig, "--agent", liveAgent, "--continue-live", "-o", noOut},                // missing --until
		{"replay", orig, "--agent", liveAgent, "--until", "1", "--continue-live"},             // missing -o
		{"replay", orig, "--agent", liveAgent, "--until", "1", "--continue-live", "-o", orig}, // overwrite original
	}
	for _, args := range usageCases {
		if r := runZygSplit(t, nil, args...); r.code != 3 {
			t.Fatalf("args %v: exit %d, want 3: %s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	// K out of range against bundle steps is a bundle-validation error (exit 2).
	if r := runZygSplit(t, nil, "replay", orig, "--agent", liveAgent, "--until", "99", "--continue-live", "-o", noOut); r.code != 2 {
		t.Fatalf("out-of-range step: exit %d, want 2: %s%s", r.code, r.stdout, r.stderr)
	}
}

func TestReplayContinueLiveWithExtendedFS(t *testing.T) {
	requireShell(t)

	// Agent that uses fs.write before step 1, reads & lists VFS after step 1,
	// writes report.txt using TEST_OUTPUT (or default) before step 2, and calls done.
	agentPath := filepath.Join(t.TempDir(), "fs-agent.sh")
	script := `#!/bin/sh
set -e
rpc() { printf '%s\n' "$1"; IFS= read -r _line; }
rpc '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}'
if [ -n "$BAD_PREFIX" ]; then
  # base64("wrong-prefix")
  rpc '{"jsonrpc":"2.0","id":2,"method":"fs.write","params":{"path":"prefix.txt","data":"d3JvbmctcHJlZml4","mode":420}}'
else
  # base64("prefix-data")
  rpc '{"jsonrpc":"2.0","id":2,"method":"fs.write","params":{"path":"prefix.txt","data":"cHJlZml4LWRhdGE=","mode":420}}'
fi
rpc '{"jsonrpc":"2.0","id":3,"method":"effect","params":{"op":"model","key":"k1","value":"b2s="}}'
rpc '{"jsonrpc":"2.0","id":4,"method":"step","params":{"name":"plan"}}'
rpc '{"jsonrpc":"2.0","id":5,"method":"fs.read","params":{"path":"prefix.txt"}}'
case "$_line" in
  *'"data":"cHJlZml4LWRhdGE="'*) ;;
  *) echo "unexpected fs.read response: $_line" >&2; exit 11 ;;
esac
rpc '{"jsonrpc":"2.0","id":6,"method":"fs.list","params":{"path":"."}}'
case "$_line" in
  *'"name":"prefix.txt"'*) ;;
  *) echo "unexpected fs.list response: $_line" >&2; exit 12 ;;
esac
if [ -n "$TEST_LIVE_REPORT" ]; then
  # base64("New report from live continuation")
  rpc '{"jsonrpc":"2.0","id":7,"method":"fs.write","params":{"path":"report.txt","data":"TmV3IHJlcG9ydCBmcm9tIGxpdmUgY29udGludWF0aW9u","mode":420}}'
else
  # base64("Original report")
  rpc '{"jsonrpc":"2.0","id":7,"method":"fs.write","params":{"path":"report.txt","data":"T3JpZ2luYWwgcmVwb3J0","mode":420}}'
fi
rpc '{"jsonrpc":"2.0","id":8,"method":"step","params":{"name":"act"}}'
rpc '{"jsonrpc":"2.0","id":9,"method":"done","params":{}}'
`
	if err := os.WriteFile(agentPath, []byte(script), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}

	// 1. Record original bundle with fs.write before and after step 1.
	workDir := t.TempDir()
	orig := filepath.Join(t.TempDir(), "orig.zip")
	if r := runZygSplit(t, nil, "record", "--dir", workDir, "--agent", "sh "+agentPath, "-o", orig); r.code != 0 {
		t.Fatalf("record failed (exit %d): %s%s", r.code, r.stdout, r.stderr)
	}
	origBytes, err := os.ReadFile(orig) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}

	// 2. Continue live from step 1 with changed output via fs.write.
	outBundle := filepath.Join(t.TempDir(), "continued-fs.zip")
	liveEnv := []string{"TEST_LIVE_REPORT=1"}
	res := runZygSplit(t, liveEnv, "replay", orig, "--agent", "sh "+agentPath, "--until", "1", "--continue-live", "-o", outBundle, "--json")
	if res.code != 0 {
		t.Fatalf("continue-live with fs.write failed (exit %d)\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}

	var got continueOutput
	if err := json.Unmarshal([]byte(res.stdout), &got); err != nil {
		t.Fatalf("unmarshal continue json %q: %v", res.stdout, err)
	}
	if got.Status != "continued" || got.ContinuedFromStep != 1 || got.Steps != 3 {
		t.Fatalf("unexpected continue output: %+v", got)
	}

	// 3. Original bundle must remain unmodified.
	afterBytes, err := os.ReadFile(orig) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origBytes, afterBytes) {
		t.Fatal("original bundle was modified during live continuation")
	}

	// 4. Continued bundle passes zyg verify and contains preserved prefix.txt + new report.txt.
	if r := runZygSplit(t, nil, "verify", outBundle); r.code != 0 {
		t.Fatalf("verify continued bundle failed (exit %d): %s%s", r.code, r.stdout, r.stderr)
	}
	store := vfs.NewMemStore()
	b, err := trace.ImportFile(outBundle, store)
	if err != nil {
		t.Fatalf("ImportFile continued bundle: %v", err)
	}
	finalRoot, err := vfs.ParseHash(b.Recording.Steps[2].Root)
	if err != nil {
		t.Fatalf("parse final root: %v", err)
	}
	w := vfs.Fork(store, vfs.Snapshot{Root: finalRoot})
	if data, err := w.ReadFile("prefix.txt"); err != nil || string(data) != "prefix-data" {
		t.Fatalf("prefix.txt = (%q, %v), want %q", string(data), err, "prefix-data")
	}
	if data, err := w.ReadFile("report.txt"); err != nil || string(data) != "New report from live continuation" {
		t.Fatalf("report.txt = (%q, %v), want %q", string(data), err, "New report from live continuation")
	}

	// 5. Continued bundle replays deterministically (matches new output, diverges on old output).
	if r := runZygSplit(t, liveEnv, "replay", outBundle, "--agent", "sh "+agentPath); r.code != 0 {
		t.Fatalf("replay of continued bundle failed (exit %d): %s%s", r.code, r.stdout, r.stderr)
	}
	if r := runZygSplit(t, nil, "replay", outBundle, "--agent", "sh "+agentPath); r.code != 1 {
		t.Fatalf("replay of continued bundle with old output: exit %d, want 1", r.code)
	}

	// 6. Divergence before checkpoint (fs.write mutates prefix.txt before step 1) fails with exit 1 and JSON output.
	noOut := filepath.Join(t.TempDir(), "diverged-out.zip")
	divRes := runZygSplit(t, []string{"BAD_PREFIX=1"}, "replay", orig, "--agent", "sh "+agentPath, "--until", "1", "--continue-live", "-o", noOut, "--json")
	if divRes.code != 1 {
		t.Fatalf("divergence before checkpoint: exit %d, want 1\nstdout: %s\nstderr: %s", divRes.code, divRes.stdout, divRes.stderr)
	}
	var divJSON map[string]any
	if err := json.Unmarshal([]byte(divRes.stdout), &divJSON); err != nil || divJSON["status"] != "diverged" {
		t.Fatalf("expected structured diverged JSON, got: %q (err=%v)", divRes.stdout, err)
	}
	if _, err := os.Stat(noOut); !os.IsNotExist(err) {
		t.Fatal("output bundle must not be written when divergence occurs before checkpoint")
	}

	// 7. Materialise RPC during CLI continue-live fails closed (no materialise root configured) with structured JSON error.
	matAgent := filepath.Join(t.TempDir(), "mat-agent.sh")
	matScript := `#!/bin/sh
rpc() { printf '%s\n' "$1"; IFS= read -r _line; }
rpc '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}'
rpc '{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":"/tmp/escape"}}'
`
	if err := os.WriteFile(matAgent, []byte(matScript), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	matRes := runZygSplit(t, nil, "replay", orig, "--agent", "sh "+matAgent, "--until", "1", "--continue-live", "-o", noOut, "--json")
	if matRes.code != 3 {
		t.Fatalf("materialise during continue-live: exit %d, want 3\nstdout: %s\nstderr: %s", matRes.code, matRes.stdout, matRes.stderr)
	}
	var matJSON map[string]any
	if err := json.Unmarshal([]byte(matRes.stdout), &matJSON); err != nil || matJSON["status"] != "error" {
		t.Fatalf("expected structured error JSON for materialise denial, got: %q (err=%v)", matRes.stdout, err)
	}

	// 8. Unsupported JSON-RPC method fails closed with exit 3 and structured JSON error.
	badAgent := filepath.Join(t.TempDir(), "bad-rpc.sh")
	badScript := `#!/bin/sh
rpc() { printf '%s\n' "$1"; IFS= read -r _line; }
rpc '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}'
rpc '{"jsonrpc":"2.0","id":2,"method":"fs.delete_everything","params":{}}'
`
	if err := os.WriteFile(badAgent, []byte(badScript), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	badRes := runZygSplit(t, nil, "replay", orig, "--agent", "sh "+badAgent, "--until", "1", "--continue-live", "-o", noOut, "--json")
	if badRes.code != 3 {
		t.Fatalf("unsupported RPC: exit %d, want 3\nstdout: %s\nstderr: %s", badRes.code, badRes.stdout, badRes.stderr)
	}
	var badJSON map[string]any
	if err := json.Unmarshal([]byte(badRes.stdout), &badJSON); err != nil || badJSON["status"] != "error" {
		t.Fatalf("expected structured error JSON for unsupported RPC, got: %q (err=%v)", badRes.stdout, err)
	}
}

func TestReplayContinueLiveRejectsInputAliases(t *testing.T) {
	requireShell(t)

	workDir := t.TempDir()
	origAbs := filepath.Join(workDir, "orig.zip")
	recorded := recordFake(t, nil, fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|k2|"+b64Ok, "step|act"))
	raw, err := os.ReadFile(recorded) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(origAbs, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	origSum := sha256.Sum256(raw)

	// Distinct live agent so if overwrite were allowed, the bundle bytes would change.
	liveAgent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|plan", "effect|model|k3|"+b64Ok, "step|branched")

	// Prepare alias paths.
	subDir := filepath.Join(workDir, "sub")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	dotDotAlias := filepath.Join(subDir, "..", "orig.zip")

	symlinkAlias := filepath.Join(workDir, "link-orig.zip")
	hasSymlink := os.Symlink(origAbs, symlinkAlias) == nil

	linkDir := filepath.Join(t.TempDir(), "linked-dir")
	hasDirSymlink := os.Symlink(workDir, linkDir) == nil
	dirSymlinkAlias := filepath.Join(linkDir, "orig.zip")

	hardlinkAlias := filepath.Join(workDir, "hardlink-orig.zip")
	hasHardlink := os.Link(origAbs, hardlinkAlias) == nil

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	cases := []struct {
		name string
		in   string
		out  string
		skip bool
	}{
		{name: "relative_in_absolute_out", in: "orig.zip", out: origAbs},
		{name: "absolute_in_relative_out", in: origAbs, out: "./orig.zip"},
		{name: "dotdot_alias", in: "orig.zip", out: dotDotAlias},
		{name: "symlink_file_alias", in: "orig.zip", out: symlinkAlias, skip: !hasSymlink},
		{name: "symlink_dir_alias", in: "orig.zip", out: dirSymlinkAlias, skip: !hasDirSymlink},
		{name: "hardlink_alias", in: "orig.zip", out: hardlinkAlias, skip: !hasHardlink},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				t.Skip("filesystem link unsupported")
			}
			res := runZygSplit(t, nil, "replay", tc.in, "--agent", liveAgent, "--until", "1", "--continue-live", "-o", tc.out, "--json")
			if res.code != 3 {
				t.Fatalf("alias %s: exit %d, want 3\nstdout: %s\nstderr: %s", tc.name, res.code, res.stdout, res.stderr)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil || payload["status"] != "error" {
				t.Fatalf("alias %s: expected structured error JSON, got %q (err=%v)", tc.name, res.stdout, err)
			}
			after, err := os.ReadFile(origAbs) //nolint:gosec
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(after) != origSum {
				t.Fatalf("alias %s: original input bundle checksum was modified", tc.name)
			}
		})
	}

	// Valid distinct output path still succeeds and leaves original untouched.
	distinctOut := filepath.Join(workDir, "continued.zip")
	okRes := runZygSplit(t, nil, "replay", "orig.zip", "--agent", liveAgent, "--until", "1", "--continue-live", "-o", distinctOut, "--json")
	if okRes.code != 0 {
		t.Fatalf("distinct output: exit %d, want 0\nstdout: %s\nstderr: %s", okRes.code, okRes.stdout, okRes.stderr)
	}
	after, err := os.ReadFile(origAbs) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(after) != origSum {
		t.Fatal("distinct output modified original bundle checksum")
	}
}
