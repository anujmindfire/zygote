package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestVerifyMarkdownEscapingAndLimits(t *testing.T) {
	step := 3
	nasty := "a|b\nline2 `code` <script>alert(1)</script> & @team"
	rep := verifyReport{Corpus: "dir--with -->odd\nname", ExitCode: 1, Recordings: []recordingResult{
		{Bundle: "x|y.zip", Verdict: verdictDiverged, Class: "effect-mismatch", Step: &step, StepName: "s|<b>", Message: nasty},
		{Bundle: "ok.zip", Verdict: verdictApproved, Class: "step-mismatch", Step: &step, ApprovalReason: nasty},
	}, Summary: verifySummary{Total: 2, Diverged: 1, Approved: 1}}

	assertContains := func(t *testing.T, md string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(md, w) {
				t.Fatalf("markdown missing %q:\n%s", w, md)
			}
		}
	}
	assertAbsent := func(t *testing.T, md string, unwanted ...string) {
		t.Helper()
		for _, w := range unwanted {
			if strings.Contains(md, w) {
				t.Fatalf("markdown unexpectedly contains %q:\n%s", w, md)
			}
		}
	}

	t.Run("escaping", func(t *testing.T) {
		md := renderVerifyMarkdown(rep, "")
		first := strings.SplitN(md, "\n", 2)[0]
		if strings.Count(first, "--") != 2 || !strings.HasPrefix(first, "<!-- zyg-verify corpus=") || !strings.HasSuffix(first, " -->") {
			t.Fatalf("marker must stay a single well-formed comment line: %q", first)
		}
		assertAbsent(t, md, "<script>", "<b>", "a|b", "@team")
		assertContains(t, md, `a\|b line2 \`+"`code\\`"+` &lt;script&gt;alert(1)&lt;/script&gt; &amp; @`+"\u200b"+"team", `x\|y.zip`, `s\|&lt;b&gt;`)
		for _, line := range strings.Split(md, "\n") {
			if strings.HasPrefix(line, "| ") && strings.Count(strings.ReplaceAll(line, `\|`, ""), "|") != 6 {
				t.Fatalf("row broke the table: %q", line)
			}
		}
	})

	t.Run("truncates messages to 300 characters", func(t *testing.T) {
		long := strings.Repeat("é", 1000)
		r := rep
		r.Recordings = []recordingResult{{Bundle: "a.zip", Verdict: verdictDiverged, Class: "step-mismatch", Step: &step, Message: long}}
		md := renderVerifyMarkdown(r, "")
		if strings.Contains(md, strings.Repeat("é", 301)) || !strings.Contains(md, strings.Repeat("é", 300)+"…") || !utf8.ValidString(md) {
			t.Fatalf("message not truncated to 300 characters")
		}
	})

	t.Run("limits rows to 50", func(t *testing.T) {
		r := verifyReport{Corpus: "c", ExitCode: 1}
		for i := range 120 {
			r.Recordings = append(r.Recordings, recordingResult{Bundle: fmt.Sprintf("r%03d.zip", i), Verdict: verdictDiverged, Class: "step-mismatch", Step: &step, Message: "m"})
		}
		md := renderVerifyMarkdown(r, "")
		if n := strings.Count(md, "step-mismatch |"); n != 50 {
			t.Fatalf("%d rows shown, want 50", n)
		}
		assertContains(t, md, "r049.zip", "...and 70 more", "### Diverged (120)")
		assertAbsent(t, md, "r050.zip")
	})

	t.Run("caps total size", func(t *testing.T) {
		huge := strings.Repeat("|", 400)
		r := verifyReport{Corpus: "c", ExitCode: 3}
		for i := range 200 {
			name := fmt.Sprintf("%s%03d", huge, i)
			rr := recordingResult{Bundle: name, Verdict: verdictDiverged, Class: "step-mismatch", Step: &step, StepName: huge, Message: huge}
			r.Recordings = append(r.Recordings, rr)
			rr.Verdict, rr.ApprovalReason = verdictApproved, huge
			r.Recordings = append(r.Recordings, rr)
			rr.Verdict, rr.Message = verdictInvalid, huge
			r.Recordings = append(r.Recordings, rr)
			r.Warnings = append(r.Warnings, approvalWarning{Recording: name, Class: "step-mismatch", Problem: problemMissing})
		}
		md := renderVerifyMarkdown(r, huge)
		if len(md) > 60000 {
			t.Fatalf("report is %d bytes, want <= 60000", len(md))
		}
		assertContains(t, md, "<!-- zyg-verify corpus=c -->", "Report truncated")
		if !utf8.ValidString(md) {
			t.Fatal("truncation split a character")
		}
	})
}
