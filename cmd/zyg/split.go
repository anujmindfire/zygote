package main

import (
	"github.com/mindfiredigital/zygote/trace"
	"github.com/spf13/cobra"
)

type splitOptions struct {
	out   string
	runs  []string
	force bool
	enc   encryptFlags
}

func runSplit(app *cliApp, opts splitOptions, archive string) int {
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

	written, err := trace.SplitFile(archive, opts.out, trace.SplitParams{Runs: opts.runs, Force: opts.force}, importOpts, exportOpts)
	if err != nil {
		app.errorf("Error: %v\n", err)
		return exitCodeFor(err)
	}
	app.printf("split %d runs from %s into %s\n", len(written), archive, opts.out)
	return 0
}

func newSplitCmd(app *cliApp) *cobra.Command {
	var opts splitOptions
	cmd := &cobra.Command{
		Use:   "split <archive.zip> -o <dir> [--run <name>]...",
		Short: "Split a multi-run archive into single-run bundles",
		Long: `Write each run of a multi-run archive (see "zyg merge") to <dir>/<run>.zip as a standard single-run bundle,
or only the runs named with --run (repeatable; an unknown name is an error). <dir> is created if needed.

Each output holds only the objects its run needs, and its trace.json is the run's original bytes, so it imports and replays exactly like
the bundle the run came from; an unencrypted bundle that was merged and split again is byte-identical to the original.

It fails closed: the archive is fully validated first (object hashes, reachability of every step and CAS-stored effect value, runs.json,
manifest versions) and on any error nothing is written. Outputs are staged and moved into place together. It refuses to overwrite an
existing file in <dir> unless --force is given. A single-run bundle is not an archive and is rejected.

An encrypted archive is opened with --identity-file / ZYG_IDENTITY_FILE or ZYG_PASSPHRASE_FILE / ZYG_PASSPHRASE. The outputs are encrypted
only with --encrypt, using the same flags as "zyg record" (--recipient, --recipients-file, --passphrase).

Exit codes: 2 the archive is unreadable, corrupt, cannot be decrypted or is a single-run bundle; 3 usage or output error.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runSplit(app, opts, args[0]))
		},
	}
	var into string
	cmd.Flags().StringVarP(&opts.out, "out", "o", "", "Output directory")
	cmd.Flags().StringVar(&into, "into", "", "Alias for --out (output directory)")
	cmd.PreRun = func(_ *cobra.Command, _ []string) {
		if opts.out == "" && into != "" {
			opts.out = into
		}
	}
	cmd.Flags().StringArrayVar(&opts.runs, "run", nil, "Run to extract (repeatable; default all runs)")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Overwrite existing files in the output directory")
	opts.enc.register(cmd)
	return cmd
}
