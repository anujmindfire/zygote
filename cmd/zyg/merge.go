package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/spf13/cobra"
)

type mergeOptions struct {
	out   string
	force bool
	enc   encryptFlags
}

// exitCodeFor maps a merge or split failure to an exit code: 2 for an unreadable or corrupt input bundle, 3 otherwise.
func exitCodeFor(err error) int {
	var inErr *trace.InputError
	if errors.As(err, &inErr) {
		return 2
	}
	return 3
}

// refuseInputOverwrite reports an error when out is the same file as one of the inputs.
func refuseInputOverwrite(out string, inputs []string) error {
	outInfo, err := os.Stat(out)
	if err != nil {
		return nil //nolint:nilerr // a missing output cannot be an input
	}
	for _, in := range inputs {
		if info, err := os.Stat(in); err == nil && os.SameFile(outInfo, info) {
			return fmt.Errorf("refusing to overwrite input %s", in)
		}
	}
	return nil
}

func runMerge(app *cliApp, opts mergeOptions, inputs []string) int {
	if opts.out == "" {
		app.errorln("Error: --out is required")
		return 3
	}
	exportOpts, err := opts.enc.exportOptions()
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 3
	}
	importOpts, err := app.importOptions()
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 3
	}
	if err := refuseInputOverwrite(opts.out, inputs); err != nil {
		app.errorf("Error: %v\n", err)
		return 3
	}
	if _, err := os.Lstat(opts.out); err == nil && !opts.force {
		app.errorf("Error: %s already exists (use --force to overwrite)\n", opts.out)
		return 3
	}

	stats, err := trace.MergeFiles(opts.out, inputs, importOpts, exportOpts)
	if err != nil {
		app.errorf("Error: %v\n", err)
		return exitCodeFor(err)
	}
	app.printf("merged %d runs into %s (%d objects, %d shared)\n", stats.Runs, opts.out, stats.Objects, stats.Shared)
	return 0
}

func newMergeCmd(app *cliApp) *cobra.Command {
	var opts mergeOptions
	cmd := &cobra.Command{
		Use:   "merge -o <out.zip> <bundle-or-archive>...",
		Short: "Merge bundles into one multi-run archive",
		Long: `Combine single-run bundles and multi-run archives into one multi-run archive (at least 2 runs in total).
The result is a corpus in a single file: "zyg verify --corpus <out.zip>" replays every run in it.

Layout of the archive (a zip):

  runs.json                 {"version":1,"format":"zygote-multi-run","runs":[{"name":"<run>","manifest":"runs/<run>/trace.json"}, ...]}
  runs/<run>/trace.json     the run's recording, the exact bytes of its original trace.json
  objects/<blake3 hex>      one shared object store; identical objects are stored once

There is no top-level trace.json, so older zyg versions refuse the archive instead of misreading it. The same inputs always
produce the same bytes. A single-run input is named after its file name without .zip; a multi-run input keeps its run names.
Names must match [A-Za-z0-9._-]+ (not "." or ".."), at most 128 characters, and be unique; a duplicate is an error naming both inputs.
On success it prints: merged N runs into <out> (M objects, K shared), where K counts objects used by more than one run.

It fails closed: every input is fully validated first (object hashes, reachability of every step and CAS-stored effect value, manifest
versions), and on any error nothing is written. The output is written atomically. It refuses to overwrite an input, and refuses to
overwrite an existing -o file unless --force is given.

Encrypted inputs are opened with --identity-file / ZYG_IDENTITY_FILE or ZYG_PASSPHRASE_FILE / ZYG_PASSPHRASE; one key applies to all
inputs. The output is encrypted only with --encrypt, using the same flags as "zyg record" (--recipient, --recipients-file, --passphrase).

Exit codes: 2 an input is unreadable, corrupt or cannot be decrypted; 3 usage or output error.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runMerge(app, opts, args))
		},
	}
	cmd.Flags().StringVarP(&opts.out, "out", "o", "", "Output archive file")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Overwrite the output file if it exists")
	opts.enc.register(cmd)
	return cmd
}
