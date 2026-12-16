package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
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
