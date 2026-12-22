package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayWhatIfSubstituteCLI(t *testing.T) {
	requireShell(t)

	// Agent branches based on the value returned by effect 0:
	// - When effect 0 returns "ok" (b2s=), it closes step "ok-path".
	// - When effect 0 returns "alt" (YWx0), it closes step "alt-path" (triggering step-mismatch).
	branchAgent := filepath.Join(t.TempDir(), "branch-agent.sh")
	script := `#!/bin/sh
rpc() { printf '%s\n' "$1"; IFS= read -r _line; }
rpc '{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}'
rpc '{"jsonrpc":"2.0","id":2,"method":"effect","params":{"op":"model","key":"decide","value":"b2s="}}'
case "$_line" in
  *YWx0*) rpc '{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"alt-path"}}' ;;
  *)      rpc '{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"ok-path"}}' ;;
esac
`
	if err := os.WriteFile(branchAgent, []byte(script), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	agentCmd := "sh " + branchAgent

	bundle := recordFake(t, nil, agentCmd)
	origBytes, err := os.ReadFile(bundle) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}

	substFile := filepath.Join(t.TempDir(), "alt.txt")
	if err := os.WriteFile(substFile, []byte("alt"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Human-readable output reports substitution and divergence.
	resText := runZygSplit(t, nil, "replay", bundle, "--agent", agentCmd, "--substitute", "0="+substFile)
	if resText.code != 1 {
		t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", resText.code, resText.stdout, resText.stderr)
	}
	if !strings.Contains(resText.stdout, "Substituted effect 0 with 3 bytes") {
		t.Fatalf("missing substitution notice in stdout: %q", resText.stdout)
	}
	if !strings.Contains(resText.stderr, "[step-mismatch] at step 1") {
		t.Fatalf("missing divergence in stderr: %q", resText.stderr)
	}

	// 2. JSON output includes substitution metadata and divergence details.
	resJSON := runZygSplit(t, nil, "replay", bundle, "--agent", agentCmd, "--substitute", "0="+substFile, "--json")
	if resJSON.code != 1 {
		t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", resJSON.code, resJSON.stdout, resJSON.stderr)
	}
	var got struct {
		Status       string `json:"status"`
		Class        string `json:"class"`
		Step         int    `json:"step"`
		Message      string `json:"message"`
		Substitution *struct {
			Seq   int `json:"seq"`
			Bytes int `json:"bytes"`
		} `json:"substitution"`
	}
	if err := json.Unmarshal([]byte(resJSON.stdout), &got); err != nil {
		t.Fatalf("unmarshal json %q: %v", resJSON.stdout, err)
	}
	if got.Status != "diverged" || got.Class != "step-mismatch" || got.Step != 1 {
		t.Fatalf("unexpected json verdict: %+v", got)
	}
	if got.Substitution == nil || got.Substitution.Seq != 0 || got.Substitution.Bytes != 3 {
		t.Fatalf("unexpected substitution metadata: %+v", got.Substitution)
	}

	// 3. Substituting identical bytes yields match with substitution metadata in JSON.
	sameFile := filepath.Join(t.TempDir(), "ok.txt")
	if err := os.WriteFile(sameFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	resMatch := runZygSplit(t, nil, "replay", bundle, "--agent", agentCmd, "--substitute", "0="+sameFile, "--json")
	if resMatch.code != 0 {
		t.Fatalf("match exit %d: %s%s", resMatch.code, resMatch.stdout, resMatch.stderr)
	}
	if !strings.Contains(resMatch.stdout, `"status":"match"`) || !strings.Contains(resMatch.stdout, `"substitution":{"seq":0,"bytes":2}`) {
		t.Fatalf("unexpected match json: %q", resMatch.stdout)
	}

	// 4. Original bundle on disk must never be modified.
	afterBytes, err := os.ReadFile(bundle) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origBytes, afterBytes) {
		t.Fatal("original bundle file was modified on disk")
	}
}

func TestReplayWhatIfValidationFailsClosed(t *testing.T) {
	requireShell(t)
	bundle := replayFixture(t)
	good := fakeAgent(t, "effect|model|k|"+b64Ok, "step|plan", "step|act")
	valFile := filepath.Join(t.TempDir(), "val.txt")
	if err := os.WriteFile(valFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		spec     string
		wantCode int
	}{
		{"missing equals", "0", 3},
		{"non-numeric seq", "abc=" + valFile, 3},
		{"negative seq", "-1=" + valFile, 3},
		{"missing file", "0=/nonexistent/whatif.txt", 3},
		{"out of range seq", "99=" + valFile, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runZygSplit(t, nil, "replay", bundle, "--agent", good, "--substitute", tc.spec, "--json")
			if res.code != tc.wantCode {
				t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", res.code, tc.wantCode, res.stdout, res.stderr)
			}
			if !strings.Contains(res.stdout, `"status":"error"`) {
				t.Fatalf("expected json error, got stdout=%q stderr=%q", res.stdout, res.stderr)
			}
		})
	}
}

func TestReplayWhatIfEncryptedAndCASBundle(t *testing.T) {
	requireShell(t)

	passFile := filepath.Join(t.TempDir(), "pass.txt")
	if err := os.WriteFile(passFile, []byte("whatif-secret-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"ZYG_PASSPHRASE_FILE=" + passFile}

	// Record a large CAS-spilled effect into an encrypted bundle (FR-2.9 + FR-9.6).
	dir := t.TempDir()
	bundle := filepath.Join(t.TempDir(), "enc-cas.zip")
	agent := fakeAgent(t, "big|model|large", "step|done")
	if res := runZygSplit(t, env, "record", "--agent", agent, "--dir", dir, "-o", bundle, "--encrypt", "--passphrase"); res.code != 0 {
		t.Fatalf("record encrypted CAS exit %d: %s%s", res.code, res.stdout, res.stderr)
	}

	substFile := filepath.Join(t.TempDir(), "override.txt")
	if err := os.WriteFile(substFile, []byte("small-override"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without key, fails closed (exit 2).
	if res := runZygSplit(t, nil, "replay", bundle, "--agent", agent, "--substitute", "0="+substFile); res.code != 2 {
		t.Fatalf("expected exit 2 without passphrase, got %d: %s%s", res.code, res.stdout, res.stderr)
	}

	// With passphrase, decrypts bundle and substitutes the CAS-stored effect cleanly.
	res := runZygSplit(t, env, "replay", bundle, "--agent", agent, "--substitute", "0="+substFile, "--json")
	if res.code != 0 {
		t.Fatalf("encrypted CAS what-if replay exit %d: %s%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, `"status":"match"`) || !strings.Contains(res.stdout, `"substitution":{"seq":0,"bytes":14}`) {
		t.Fatalf("unexpected json output: %q", res.stdout)
	}
}
