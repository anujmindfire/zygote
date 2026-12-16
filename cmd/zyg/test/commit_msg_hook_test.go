package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitMsgHook(t *testing.T) {
	script := filepath.Join("..", "..", "..", "scripts", "hooks", "commit-msg.sh")
	const dco = "\n\nSigned-off-by: Test User <test@example.com>\n"

	runHook := func(t *testing.T, msg string, extraArgs ...string) (string, error) {
		t.Helper()
		msgFile := filepath.Join(t.TempDir(), "COMMIT_EDITMSG")
		if err := os.WriteFile(msgFile, []byte(msg), 0o600); err != nil {
			t.Fatal(err)
		}
		args := append([]string{script, msgFile}, extraArgs...)
		cmd := exec.CommandContext(t.Context(), "bash", args...) //nolint:gosec // invokes checked-in commit-msg hook script
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	validCases := []struct {
		name string
		msg  string
		args []string
	}{
		{name: "single_scope", msg: "fix(ci): resolve lint failure" + dco},
		{name: "multi_scope", msg: "test(vfs,cli): add SRS regression tests" + dco},
		{name: "three_scopes", msg: "refactor(vfs,trace,mcp): consolidate helpers" + dco},
		{name: "no_scope", msg: "feat: add initial support" + dco},
		{name: "breaking_multi_scope", msg: "feat(vfs,trace)!: update tree format" + dco},
		{name: "merge_commit", msg: "Merge pull request #2 from user/branch\n"},
		{name: "revert_commit", msg: "Revert \"feat: add feature\"\n"},
		{name: "legacy_dco_flag_valid_subject", msg: "test(vfs,cli): pre-policy commit\n", args: []string{"--allow-legacy-dco"}},
	}
	for _, tc := range validCases {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			if out, err := runHook(t, tc.msg, tc.args...); err != nil {
				t.Fatalf("expected commit message to pass, got err=%v\n%s", err, out)
			}
		})
	}

	invalidCases := []struct {
		name    string
		msg     string
		args    []string
		wantErr string
	}{
		{name: "missing_dco", msg: "fix(ci): missing sign-off\n", wantErr: "missing a DCO Signed-off-by trailer"},
		{name: "invalid_type", msg: "unknown(ci): bad type" + dco, wantErr: "does not follow Conventional Commits"},
		{name: "empty_scope", msg: "fix(): empty scope" + dco, wantErr: "does not follow Conventional Commits"},
		{name: "trailing_comma_scope", msg: "test(vfs,): trailing comma" + dco, wantErr: "does not follow Conventional Commits"},
		{name: "leading_comma_scope", msg: "test(,cli): leading comma" + dco, wantErr: "does not follow Conventional Commits"},
		{name: "space_in_scope", msg: "test(vfs, cli): space in scope" + dco, wantErr: "does not follow Conventional Commits"},
		{name: "legacy_dco_still_checks_conventional", msg: "bad subject without type\n", args: []string{"--allow-legacy-dco"}, wantErr: "does not follow Conventional Commits"},
		{name: "unknown_option", msg: "fix(ci): ok" + dco, args: []string{"--bogus"}, wantErr: "Unknown commit-msg validation option"},
	}
	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			out, err := runHook(t, tc.msg, tc.args...)
			if err == nil {
				t.Fatalf("expected commit message to fail, but passed:\n%s", out)
			}
			if !strings.Contains(out, tc.wantErr) {
				t.Fatalf("expected output to contain %q, got:\n%s", tc.wantErr, out)
			}
		})
	}
}
