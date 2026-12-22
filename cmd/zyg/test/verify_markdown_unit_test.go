package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestVerifyMarkdownEscapingAndLimits(t *testing.T) {
	requireShell(t)
	tmp := t.TempDir()
	corpus := filepath.Join(tmp, "dir--with -->odd")
	if err := os.MkdirAll(corpus, 0o750); err != nil {
		t.Fatal(err)
	}

	// Create a valid bundle with a special character in its filename.
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, err := rec.Recorder().Record("model", "k1", func() ([]byte, error) { return []byte("ok"), nil }); err != nil {
		t.Fatal(err)
	}
	rec.Step("s|<b>")
	bundlePath := filepath.Join(corpus, "x|y.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}

	// Diverging agent with long UTF-8 step name and @team mention to trigger step-mismatch
	// (whose message embeds the step name), exercising escaping and 300-rune message truncation.
	longStep := "@team-" + strings.Repeat("é", 400)
	agent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|"+longStep)
	mdPath := filepath.Join(tmp, "report.md")
	res := runZygSplit(t, nil, "verify", "--corpus", corpus, "--agent", agent, "--markdown", mdPath)
	if res.code != 1 {
		t.Fatalf("verify exit=%d, want 1 (stdout=%s stderr=%s)", res.code, res.stdout, res.stderr)
	}

	raw, err := os.ReadFile(mdPath) //nolint:gosec // test reads markdown report in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	md := string(raw)
	if !utf8.ValidString(md) {
		t.Fatal("markdown output is not valid UTF-8")
	}
	first := strings.SplitN(md, "\n", 2)[0]
	if strings.Count(first, "--") != 2 || !strings.HasPrefix(first, "<!-- zyg-verify corpus=") || !strings.HasSuffix(first, " -->") {
		t.Fatalf("marker must stay a single well-formed comment line: %q", first)
	}
	if strings.Contains(md, "<b>") || strings.Contains(md, "@team") {
		t.Fatalf("markdown failed to escape HTML tag or @mention:\n%s", md)
	}
	if strings.Contains(md, strings.Repeat("é", 301)) || !strings.Contains(md, "…") {
		t.Fatalf("markdown failed to truncate long UTF-8 message to 300 chars:\n%s", md)
	}
	if !strings.Contains(md, `x\|y.zip`) {
		t.Fatalf("markdown failed to escape pipe in bundle name:\n%s", md)
	}
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "| ") && strings.Count(strings.ReplaceAll(line, `\|`, ""), "|") != 6 {
			t.Fatalf("row broke markdown table: %q", line)
		}
	}

	// Verify row limit (50) with 55 invalid bundles.
	bigCorpus := filepath.Join(tmp, "big")
	if err := os.MkdirAll(bigCorpus, 0o750); err != nil {
		t.Fatal(err)
	}
	for i := range 55 {
		p := filepath.Join(bigCorpus, fmt.Sprintf("r%03d.zip", i))
		if err := os.WriteFile(p, []byte("not-a-zip"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bigMDPath := filepath.Join(tmp, "big.md")
	res2 := runZygSplit(t, nil, "verify", "--corpus", bigCorpus, "--agent", "true", "--markdown", bigMDPath)
	if res2.code != 2 {
		t.Fatalf("invalid corpus exit=%d, want 2", res2.code)
	}
	bigRaw, err := os.ReadFile(bigMDPath) //nolint:gosec // test reads markdown report in t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	bigMD := string(bigRaw)
	if len(bigMD) > 60000 {
		t.Fatalf("report is %d bytes, want <= 60000", len(bigMD))
	}
	if !strings.Contains(bigMD, "...and 5 more") {
		t.Fatalf("expected row cap truncation notice in:\n%s", bigMD)
	}
}
