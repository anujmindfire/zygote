package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
	"github.com/spf13/cobra"
)

const (
	verifySchemaVersion = 1
	verdictApproved     = "approved"
)

type verifyOptions struct {
	corpus    string
	agent     string
	json      bool
	timeout   time.Duration
	approvals string
	approve   []string
	reason    string
	markdown  string
	workers   int
	verifyKey string
}

func runVerifyBundle(app *cliApp, opts verifyOptions, bundlePath string) int {
	store := vfs.NewMemStore()
	emitSingleJSON := func(valid bool, sigStatus, errMsg string, code int) int {
		out := map[string]any{
			"schema_version": verifySchemaVersion,
			"bundle":         bundlePath,
			"valid":          valid,
			"signature":      sigStatus,
			"exit_code":      code,
		}
		if errMsg != "" {
			out["error"] = errMsg
		}
		b, _ := json.Marshal(out)
		app.println(string(b))
		return code
	}

	var extraOpts []trace.ImportOption
	if opts.verifyKey != "" {
		k, err := trace.LoadPublicKey(opts.verifyKey)
		if err != nil {
			if opts.json {
				return emitSingleJSON(false, "error", fmt.Sprintf("loading public key: %v", err), 2)
			}
			app.errorf("Error loading public key: %v\n", err)
			return 2
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	bundle, err := app.loadBundle(bundlePath, store, extraOpts...)
	if err != nil {
		if opts.json {
			return emitSingleJSON(false, "invalid", err.Error(), 2)
		}
		app.errorf("Verification failed: %v\n", err)
		return 2
	}

	switch {
	case opts.verifyKey != "":
		if opts.json {
			return emitSingleJSON(true, "valid", "", 0)
		}
		app.printf("Bundle verified successfully. Signature: valid (verified with %s)\n", opts.verifyKey)
	case len(bundle.Signature) > 0:
		if opts.json {
			return emitSingleJSON(true, "present_unverified", "", 0)
		}
		app.println("Bundle integrity valid. Signature: present (unverified, provide --verify-key to verify)")
	default:
		if opts.json {
			return emitSingleJSON(true, "none", "", 0)
		}
		app.println("Bundle integrity valid. Signature: none")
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

func (app *cliApp) printVerifyReport(asJSON bool, rep verifyReport, showApproved bool) {
	if asJSON {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			app.errorf("Error encoding report: %v\n", err)
			return
		}
		app.println(string(b))
		return
	}

	app.printf("zyg verify: %d recordings\n", rep.Summary.Total)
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
		app.println(line)
	}
	s := rep.Summary
	if showApproved {
		app.printf("%d passed, %d approved, %d diverged, %d invalid, %d error  (exit %d)\n", s.Matched, s.Approved, s.Diverged, s.Invalid, s.Error, rep.ExitCode)
		return
	}
	app.printf("%d passed, %d diverged, %d invalid, %d error  (exit %d)\n", s.Matched, s.Diverged, s.Invalid, s.Error, rep.ExitCode)
}

func (app *cliApp) printStaleWarnings(warnings []approvalWarning) {
	for _, w := range warnings {
		app.errorf("warning: stale approval %s%s [%s]: %s\n", w.Recording, stepText(w.Step), w.Class, w.why())
	}
}

// approveRecordings records the current divergence of each requested recording in the approvals file.
func approveRecordings(app *cliApp, opts verifyOptions, path string, entries []approval, results []recordingResult) bool {
	for _, name := range opts.approve {
		i := slices.IndexFunc(results, func(r recordingResult) bool { return r.Bundle == name })
		if r := results[i]; r.Verdict != verdictDiverged {
			app.errorf("Error: --approve %s: recording is %s, only a diverged recording can be approved\n", name, r.Verdict)
			return false
		}
	}
	if err := writeApprovals(path, mergeApprovals(entries, results, opts.approve, opts.reason)); err != nil {
		app.errorf("Error writing approvals file %s: %v\n", path, err)
		return false
	}
	return true
}

// earlyFail writes the markdown/JSON report (when requested) for a run that stopped before replaying and returns exit code 3.
func earlyFail(app *cliApp, opts verifyOptions, msg string) int {
	rep := verifyReport{
		SchemaVersion: verifySchemaVersion,
		Corpus:        opts.corpus,
		ExitCode:      3,
		Recordings:    []recordingResult{},
		Warnings:      []approvalWarning{},
	}
	if opts.json {
		out := map[string]any{
			"schema_version": rep.SchemaVersion,
			"corpus":         rep.Corpus,
			"exit_code":      rep.ExitCode,
			"error":          msg,
			"recordings":     rep.Recordings,
			"warnings":       rep.Warnings,
		}
		b, _ := json.Marshal(out)
		app.println(string(b))
	}
	writeVerifyMarkdown(app.stderr, opts.markdown, rep, msg)
	return 3
}

// archiveCorpus opens a corpus given as one file: a multi-run archive (one recording per run, named by run)
// or a single-run bundle (one recording named by its file name). An unreadable file is one invalid recording.
func (app *cliApp) archiveCorpus(ctx context.Context, path, agentCmd string, timeout time.Duration, extra ...trace.ImportOption) ([]string, func(string) replayOutcome) {
	base := filepath.Base(path)
	a, err := app.openArchive(path, extra...)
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
		return app.replayRun(ctx, a, name, agentCmd, timeout)
	}
}

func runVerify(app *cliApp, opts verifyOptions) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if opts.agent == "" {
		app.errorln("Error: --agent is required")
		return earlyFail(app, opts, "--agent is required")
	}
	if opts.corpus == "" {
		app.errorln("Error: --corpus is required")
		return earlyFail(app, opts, "--corpus is required")
	}
	if len(opts.approve) > 0 && strings.TrimSpace(opts.reason) == "" {
		app.errorln("Error: --reason is required with --approve")
		return earlyFail(app, opts, "--reason is required with --approve")
	}

	var extraOpts []trace.ImportOption
	if opts.verifyKey != "" {
		k, err := trace.LoadPublicKey(opts.verifyKey)
		if err != nil {
			app.errorf("Error loading public key: %v\n", err)
			return earlyFail(app, opts, fmt.Sprintf("loading public key: %v", err))
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	corpusInfo, statErr := os.Stat(opts.corpus)
	fileCorpus := statErr == nil && !corpusInfo.IsDir()
	approvalsPath := opts.approvals
	if approvalsPath == "" {
		approvalsPath = corpusApprovalsPath(opts.corpus, fileCorpus)
	}
	entries, haveApprovals, err := loadApprovals(approvalsPath)
	if err != nil {
		app.errorf("Error: approvals file %s: %v\n", approvalsPath, err)
		return earlyFail(app, opts, fmt.Sprintf("approvals file %s: %v", approvalsPath, err))
	}

	var names []string
	var replay func(name string) replayOutcome
	if fileCorpus {
		names, replay = app.archiveCorpus(ctx, opts.corpus, opts.agent, opts.timeout, extraOpts...)
	} else {
		if names, err = listCorpus(opts.corpus); err != nil {
			app.errorf("Error reading corpus: %v\n", err)
			return earlyFail(app, opts, fmt.Sprintf("reading corpus: %v", err))
		}
		replay = func(name string) replayOutcome {
			return app.replayBundle(ctx, filepath.Join(opts.corpus, name), opts.agent, opts.timeout, extraOpts...)
		}
	}
	var unknown []string
	for _, name := range opts.approve {
		if !slices.Contains(names, name) {
			app.errorf("Error: --approve %s: recording not found in corpus\n", name)
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return earlyFail(app, opts, "--approve: recording not found in corpus: "+strings.Join(unknown, ", "))
	}

	rep := verifyReport{SchemaVersion: verifySchemaVersion, Corpus: opts.corpus, Recordings: []recordingResult{}, Warnings: []approvalWarning{}}
	if len(names) == 0 {
		app.errorln("no bundles found")
		rep.ExitCode = 2
		rep.Warnings = applyApprovals(nil, entries)
		if opts.json {
			app.printVerifyReport(true, rep, haveApprovals)
		} else {
			app.printStaleWarnings(rep.Warnings)
		}
		writeVerifyMarkdown(app.stderr, opts.markdown, rep, "no bundles found in the corpus")
		return rep.ExitCode
	}

	if opts.workers < 1 {
		app.errorf("Error: --workers must be >= 1, got %d\n", opts.workers)
		return earlyFail(app, opts, fmt.Sprintf("--workers must be >= 1, got %d", opts.workers))
	}
	slog.Debug("starting corpus verify", "corpus", opts.corpus, "recordings", len(names), "workers", opts.workers)
	rep.Recordings = replayCorpusParallel(names, opts.workers, replay)

	if len(opts.approve) > 0 {
		if !approveRecordings(app, opts, approvalsPath, entries, rep.Recordings) {
			return earlyFail(app, opts, "--approve failed; see the job log")
		}
		if entries, _, err = loadApprovals(approvalsPath); err != nil {
			app.errorf("Error: approvals file %s: %v\n", approvalsPath, err)
			return earlyFail(app, opts, fmt.Sprintf("approvals file %s: %v", approvalsPath, err))
		}
		haveApprovals = true
	}

	rep.Warnings = applyApprovals(rep.Recordings, entries)
	for _, r := range rep.Recordings {
		rep.Summary.add(r.Verdict)
	}
	rep.ExitCode = verifyExitCode(rep.Summary)
	app.printVerifyReport(opts.json, rep, haveApprovals)
	if !opts.json {
		app.printStaleWarnings(rep.Warnings)
	}
	writeVerifyMarkdown(app.stderr, opts.markdown, rep, "")
	return rep.ExitCode
}

func newVerifyCmd(app *cliApp) *cobra.Command {
	var opts verifyOptions
	cmd := &cobra.Command{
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
Note: version 1 approvals match on (recording, step, class) and do not pin a specific expected/actual world hash; a subsequent
different world-hash divergence at the same (recording, step, class) will also match until the recording is re-baselined or the approval is removed.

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
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				return exitCodeErr(runVerifyBundle(app, opts, args[0]))
			}
			return exitCodeErr(runVerify(app, opts))
		},
	}

	cmd.Flags().StringVar(&opts.corpus, "corpus", "", "Directory of *.zip bundles, a single-run bundle, or a merged multi-run archive to replay")
	cmd.Flags().StringVar(&opts.agent, "agent", "", "Trusted agent command to run via sh -c")
	cmd.Flags().BoolVar(&opts.json, "json", false, "Output machine-readable JSON")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", 5*time.Minute, "Per-recording time limit; a timeout is reported as an error")
	cmd.Flags().StringVar(&opts.approvals, "approvals", "", "Approvals file (default <corpus>/.zygote/approvals.yaml, or <dir of corpus file>/.zygote/approvals.yaml)")
	cmd.Flags().StringArrayVar(&opts.approve, "approve", nil, "Approve the current divergence of a recording (repeatable)")
	cmd.Flags().StringVar(&opts.reason, "reason", "", "Reason recorded with --approve")
	cmd.Flags().StringVar(&opts.markdown, "markdown", "", "Also write a PR-comment-ready Markdown report to this file")
	cmd.Flags().IntVarP(&opts.workers, "workers", "j", max(1, runtime.NumCPU()), "Maximum concurrent corpus replay workers (NFR-2.5)")
	cmd.Flags().StringVar(&opts.verifyKey, "verify-key", "", "Public key file to verify bundle signature")
	return cmd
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
