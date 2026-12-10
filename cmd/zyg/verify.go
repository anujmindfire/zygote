// Package main provides the CLI for Zygote.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mindfire/zygote/trace"
	"github.com/mindfire/zygote/vfs"
	"github.com/spf13/cobra"
)

const (
	verifySchemaVersion = 1
	verdictApproved     = "approved"
)

var (
	verifyCorpus    string
	verifyAgent     string
	verifyJSON      bool
	verifyTimeout   time.Duration
	verifyApprovals string
	verifyApprove   []string
	verifyReason    string
	verifyMarkdown  string
	verifyWorkers   int
	verifyKey       string
)

func runVerifyBundle(bundlePath string) int {
	store := vfs.NewMemStore()

	var extraOpts []trace.ImportOption
	if verifyKey != "" {
		k, err := trace.LoadPublicKey(verifyKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error loading public key: %v\n", err)
			return 2
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	bundle, err := loadBundle(bundlePath, store, extraOpts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Verification failed: %v\n", err)
		return 2
	}

	switch {
	case verifyKey != "":
		fmt.Printf("Bundle verified successfully. Signature: valid (verified with %s)\n", verifyKey)
	case len(bundle.Signature) > 0:
		fmt.Println("Bundle integrity valid. Signature: present (unverified, provide --verify-key to verify)")
	default:
		fmt.Println("Bundle integrity valid. Signature: none")
	}
	return 0
}

type recordingResult struct {
	Bundle         string `json:"bundle"`
	Verdict        string `json:"verdict"`
	Class          string `json:"class,omitempty"`
	Step           *int   `json:"step,omitempty"`
	StepName       string `json:"step_name,omitempty"`
	Message        string `json:"message,omitempty"`
	ApprovalReason string `json:"approval_reason,omitempty"`
	DurationMs     int64  `json:"duration_ms"`
}

type verifySummary struct {
	Total    int `json:"total"`
	Matched  int `json:"matched"`
	Approved int `json:"approved"`
	Diverged int `json:"diverged"`
	Invalid  int `json:"invalid"`
	Error    int `json:"error"`
}

type verifyReport struct {
	SchemaVersion int               `json:"schema_version"`
	Corpus        string            `json:"corpus"`
	Summary       verifySummary     `json:"summary"`
	ExitCode      int               `json:"exit_code"`
	Recordings    []recordingResult `json:"recordings"`
	Warnings      []approvalWarning `json:"warnings"`
}

// verifyExitCode maps a corpus summary to the process exit code. For mixed results the precedence is
// harness error (3) over invalid bundle (2) over divergence (1) over all matched (0).
// Approved divergences count as matched.
func verifyExitCode(s verifySummary) int {
	switch {
	case s.Error > 0:
		return 3
	case s.Invalid > 0:
		return 2
	case s.Diverged > 0:
		return 1
	}
	return 0
}

func listCorpus(dir string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".zip") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			if target, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && target.IsDir() {
				continue
			}
		}
		names = append(names, e.Name())
	}
	return names, nil
}

func toRecordingResult(name string, o replayOutcome, elapsed time.Duration) recordingResult {
	res := recordingResult{Bundle: name, Verdict: o.Verdict, DurationMs: elapsed.Milliseconds()}
	switch o.Verdict {
	case verdictDiverged:
		step := o.Divergence.Step
		res.Class = string(o.Divergence.Class)
		res.Step = &step
		res.StepName = o.StepName
		res.Message = o.Divergence.Message
	case verdictInvalid, verdictError:
		res.Message = o.errMessage()
	}
	return res
}

func (s *verifySummary) add(verdict string) {
	s.Total++
	switch verdict {
	case verdictMatch:
		s.Matched++
	case verdictApproved:
		s.Approved++
	case verdictDiverged:
		s.Diverged++
	case verdictInvalid:
		s.Invalid++
	default:
		s.Error++
	}
}

func printVerifyReport(rep verifyReport, showApproved bool) {
	if verifyJSON {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error encoding report: %v\n", err)
			return
		}
		fmt.Println(string(b))
		return
	}

	fmt.Printf("zyg verify: %d recordings\n", rep.Summary.Total)
	for _, r := range rep.Recordings {
		label := map[string]string{verdictMatch: "PASS", verdictApproved: "APPROVED", verdictDiverged: "DIVERGED", verdictInvalid: "INVALID", verdictError: "ERROR"}[r.Verdict]
		line := fmt.Sprintf("  %-8s  %s", label, r.Bundle)
		switch r.Verdict {
		case verdictDiverged:
			line += fmt.Sprintf("  [%s] step %d: %s", r.Class, *r.Step, r.Message)
		case verdictApproved:
			line += fmt.Sprintf("  [%s] step %d: %s  (approved: %s)", r.Class, *r.Step, r.Message, r.ApprovalReason)
		case verdictInvalid, verdictError:
			line += "  " + r.Message
		}
		fmt.Println(line)
	}
	s := rep.Summary
	if showApproved {
		fmt.Printf("%d passed, %d approved, %d diverged, %d invalid, %d error  (exit %d)\n", s.Matched, s.Approved, s.Diverged, s.Invalid, s.Error, rep.ExitCode)
		return
	}
	fmt.Printf("%d passed, %d diverged, %d invalid, %d error  (exit %d)\n", s.Matched, s.Diverged, s.Invalid, s.Error, rep.ExitCode)
}

func printStaleWarnings(warnings []approvalWarning) {
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "warning: stale approval %s%s [%s]: %s\n", w.Recording, stepText(w.Step), w.Class, w.why())
	}
}

// approveRecordings records the current divergence of each requested recording in the approvals file.
func approveRecordings(path string, entries []approval, results []recordingResult) bool {
	for _, name := range verifyApprove {
		i := slices.IndexFunc(results, func(r recordingResult) bool { return r.Bundle == name })
		if r := results[i]; r.Verdict != verdictDiverged {
			fmt.Fprintf(os.Stderr, "Error: --approve %s: recording is %s, only a diverged recording can be approved\n", name, r.Verdict)
			return false
		}
	}
	if err := writeApprovals(path, mergeApprovals(entries, results, verifyApprove, verifyReason)); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing approvals file %s: %v\n", path, err)
		return false
	}
	return true
}

// earlyFail writes the markdown report (when requested) for a run that stopped before replaying and returns code.
func earlyFail(code int, msg string, warnings []approvalWarning) int {
	if warnings == nil {
		warnings = []approvalWarning{}
	}
	rep := verifyReport{SchemaVersion: verifySchemaVersion, Corpus: verifyCorpus, ExitCode: code, Recordings: []recordingResult{}, Warnings: warnings}
	writeVerifyMarkdown(rep, msg)
	return code
}

// archiveCorpus opens a corpus given as one file: a multi-run archive (one recording per run, named by run)
// or a single-run bundle (one recording named by its file name). An unreadable file is one invalid recording.
func archiveCorpus(path, agentCmd string, timeout time.Duration, extra ...trace.ImportOption) ([]string, func(string) replayOutcome) {
	base := filepath.Base(path)
	a, err := openArchive(path, extra...)
	if err != nil {
		o := failedReplay(verdictInvalid, stageImport, err)
		return []string{base}, func(string) replayOutcome { return o }
	}
	names := a.Runs()
	if !a.Multi() {
		names = []string{base}
	}
	return names, func(name string) replayOutcome {
		if !a.Multi() {
			name = ""
		}
		return replayRun(context.Background(), a, name, agentCmd, timeout)
	}
}

func runVerify() int {
	if verifyAgent == "" {
		fmt.Fprintln(os.Stderr, "Error: --agent is required")
		return earlyFail(3, "--agent is required", nil)
	}
	if verifyCorpus == "" {
		fmt.Fprintln(os.Stderr, "Error: --corpus is required")
		return earlyFail(3, "--corpus is required", nil)
	}
	if len(verifyApprove) > 0 && strings.TrimSpace(verifyReason) == "" {
		fmt.Fprintln(os.Stderr, "Error: --reason is required with --approve")
		return earlyFail(3, "--reason is required with --approve", nil)
	}

	var extraOpts []trace.ImportOption
	if verifyKey != "" {
		k, err := trace.LoadPublicKey(verifyKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error loading public key: %v\n", err)
			return earlyFail(3, fmt.Sprintf("loading public key: %v", err), nil)
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	corpusInfo, statErr := os.Stat(verifyCorpus)
	fileCorpus := statErr == nil && !corpusInfo.IsDir()
	approvalsPath := verifyApprovals
	if approvalsPath == "" {
		approvalsPath = corpusApprovalsPath(verifyCorpus, fileCorpus)
	}
	entries, haveApprovals, err := loadApprovals(approvalsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: approvals file %s: %v\n", approvalsPath, err)
		return earlyFail(3, fmt.Sprintf("approvals file %s: %v", approvalsPath, err), nil)
	}

	var names []string
	var replay func(name string) replayOutcome
	if fileCorpus {
		names, replay = archiveCorpus(verifyCorpus, verifyAgent, verifyTimeout, extraOpts...)
	} else {
		if names, err = listCorpus(verifyCorpus); err != nil {
			fmt.Fprintf(os.Stderr, "Error reading corpus: %v\n", err)
			return earlyFail(3, fmt.Sprintf("reading corpus: %v", err), nil)
		}
		replay = func(name string) replayOutcome {
			return replayBundle(context.Background(), filepath.Join(verifyCorpus, name), verifyAgent, verifyTimeout, extraOpts...)
		}
	}
	var unknown []string
	for _, name := range verifyApprove {
		if !slices.Contains(names, name) {
			fmt.Fprintf(os.Stderr, "Error: --approve %s: recording not found in corpus\n", name)
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return earlyFail(3, "--approve: recording not found in corpus: "+strings.Join(unknown, ", "), nil)
	}

	rep := verifyReport{SchemaVersion: verifySchemaVersion, Corpus: verifyCorpus, Recordings: []recordingResult{}, Warnings: []approvalWarning{}}
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "no bundles found")
		rep.ExitCode = 2
		rep.Warnings = applyApprovals(nil, entries)
		if verifyJSON {
			printVerifyReport(rep, haveApprovals)
		} else {
			printStaleWarnings(rep.Warnings)
		}
		writeVerifyMarkdown(rep, "no bundles found in the corpus")
		return rep.ExitCode
	}

	if verifyWorkers < 1 {
		fmt.Fprintf(os.Stderr, "Error: --workers must be >= 1, got %d\n", verifyWorkers)
		return earlyFail(3, fmt.Sprintf("--workers must be >= 1, got %d", verifyWorkers), nil)
	}
	slog.Debug("starting corpus verify", "corpus", verifyCorpus, "recordings", len(names), "workers", verifyWorkers)
	rep.Recordings = replayCorpusParallel(names, verifyWorkers, replay)

	if len(verifyApprove) > 0 {
		if !approveRecordings(approvalsPath, entries, rep.Recordings) {
			return earlyFail(3, "--approve failed; see the job log", nil)
		}
		if entries, _, err = loadApprovals(approvalsPath); err != nil {
			fmt.Fprintf(os.Stderr, "Error: approvals file %s: %v\n", approvalsPath, err)
			return earlyFail(3, fmt.Sprintf("approvals file %s: %v", approvalsPath, err), nil)
		}
		haveApprovals = true
	}

	rep.Warnings = applyApprovals(rep.Recordings, entries)
	for _, r := range rep.Recordings {
		rep.Summary.add(r.Verdict)
	}
	rep.ExitCode = verifyExitCode(rep.Summary)
	printVerifyReport(rep, haveApprovals)
	if !verifyJSON {
		printStaleWarnings(rep.Warnings)
	}
	writeVerifyMarkdown(rep, "")
	return rep.ExitCode
}

var verifyCmd = &cobra.Command{
	Use:   "verify [run.zip] | verify --corpus <dir|file> --agent <cmd>",
	Short: "Verify bundle integrity/signature or replay a corpus of recordings",
	Long: `Verify either a single bundle's cryptographic integrity and detached Ed25519 signature ("zyg verify <run.zip> [--verify-key <pub>]"),
or replay every *.zip bundle directly inside --corpus against the agent and report a verdict per recording.
--corpus may also be a single file: a multi-run archive made by "zyg merge" (each run is one recording, named by its run name,
replayed straight from the archive) or a single-run bundle. A file corpus that is unreadable or corrupt is one invalid recording.
The verdicts are match, approved, diverged (class, step and message), invalid (unreadable, corrupt or undecryptable bundle) or error (harness failure or timeout).

Encrypted bundles are opened with --identity-file / ZYG_IDENTITY_FILE or ZYG_PASSPHRASE_FILE / ZYG_PASSPHRASE; one key applies to the whole corpus.
Detached Ed25519 bundle signatures can be verified with --verify-key <public-key-file>.

Approvals mark an intentional divergence as expected. They live in <corpus>/.zygote/approvals.yaml, or for a file corpus in
<directory of the file>/.zygote/approvals.yaml (override with --approvals). For a merged archive the recording is the run name:

  version: 1
  approvals:
    - recording: checkout-flow.zip
      step: 3
      class: effect-mismatch
      reason: "switched to new pricing API"

An approval applies only to a recording diverging at exactly that step with exactly that class; any other divergence is reported as diverged again.
Only diverged recordings can be approved; invalid and error results are never affected. Approved recordings do not fail the run.
A missing approvals file means no approvals. An unreadable or invalid file (bad YAML, unknown field, version other than 1,
empty recording, class or reason, unknown class, duplicate entry) exits 3 before anything is replayed.

Approvals that no longer apply (recording missing from the corpus, now matching, or diverging differently) are reported as stale warnings
(stderr, or "warnings" in --json) and never change the exit code.

To approve current divergences, run verify with --approve <recording> (repeatable) and --reason "<text>". Each named recording must be
diverged; otherwise nothing is written and verify exits 3. The approvals file is rewritten atomically, sorted, keeping other entries.

--markdown <file> additionally writes a Markdown report to <file> (atomically, with or without --json). It starts with a hidden
"<!-- zyg-verify corpus=<corpus> -->" marker line, then the overall result, a table of unapproved divergences (recording, step,
step name, class, message), approved divergences listed separately, invalid and error recordings, and stale approval warnings.
Cells are escaped and messages truncated to 300 characters; sections show at most 50 rows and the whole file stays under 60,000
characters. The file is also written when the run stops early (bad approvals file, unreadable or empty corpus) and contains the error.
A failure to write it is reported on stderr and does not change the exit code.

Exit codes, with precedence for mixed results (highest wins):
  3  harness error: an agent failed or timed out, the corpus cannot be read, or the approvals file or --approve usage is invalid
  2  invalid bundle (or an empty corpus)
  1  unapproved divergence
  0  every recording matched or was approved`,
	Args: cobra.MaximumNArgs(1),
	Run: func(_ *cobra.Command, args []string) {
		if len(args) == 1 {
			os.Exit(runVerifyBundle(args[0]))
		}
		os.Exit(runVerify())
	},
}

func init() {
	verifyCmd.Flags().StringVar(&verifyCorpus, "corpus", "", "Directory of *.zip bundles, a single-run bundle, or a merged multi-run archive to replay")
	verifyCmd.Flags().StringVar(&verifyAgent, "agent", "", "Agent command to run")
	verifyCmd.Flags().BoolVar(&verifyJSON, "json", false, "Output machine-readable JSON")
	verifyCmd.Flags().DurationVar(&verifyTimeout, "timeout", 5*time.Minute, "Per-recording time limit; a timeout is reported as an error")
	verifyCmd.Flags().StringVar(&verifyApprovals, "approvals", "", "Approvals file (default <corpus>/.zygote/approvals.yaml, or <dir of corpus file>/.zygote/approvals.yaml)")
	verifyCmd.Flags().StringArrayVar(&verifyApprove, "approve", nil, "Approve the current divergence of a recording (repeatable)")
	verifyCmd.Flags().StringVar(&verifyReason, "reason", "", "Reason recorded with --approve")
	verifyCmd.Flags().StringVar(&verifyMarkdown, "markdown", "", "Also write a PR-comment-ready Markdown report to this file")
	verifyCmd.Flags().IntVarP(&verifyWorkers, "workers", "j", max(1, runtime.NumCPU()), "Maximum concurrent corpus replay workers (NFR-2.5)")
	verifyCmd.Flags().StringVar(&verifyKey, "verify-key", "", "Public key file to verify bundle signature")
	rootCmd.AddCommand(verifyCmd)
}

// replayCorpusParallel replays all recordings using a bounded worker pool of size workers
// while preserving the exact deterministic input ordering of names (SRS NFR-2.5).
func replayCorpusParallel(names []string, workers int, replay func(string) replayOutcome) []recordingResult {
	results := make([]recordingResult, len(names))
	if workers <= 1 || len(names) <= 1 {
		for i, name := range names {
			start := time.Now()
			results[i] = toRecordingResult(name, replay(name), time.Since(start))
		}
		return results
	}
	if workers > len(names) {
		workers = len(names)
	}

	jobs := make(chan int, len(names))
	for i := range names {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				name := names[idx]
				start := time.Now()
				o := replay(name)
				results[idx] = toRecordingResult(name, o, time.Since(start))
			}
		}()
	}
	wg.Wait()
	return results
}
