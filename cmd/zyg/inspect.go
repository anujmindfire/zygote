// Package main provides the CLI for Zygote.
package main

import (
	"encoding/json"

	"github.com/mindfire/zygote/trace"
	"github.com/mindfire/zygote/vfs"
	"github.com/spf13/cobra"
)

type inspectOptions struct {
	effects   bool
	meta      bool
	verifyKey string
}

func runInspect(app *cliApp, opts inspectOptions, bundlePath string) int {
	store := vfs.NewMemStore()

	var extraOpts []trace.ImportOption
	if opts.verifyKey != "" {
		k, err := trace.LoadPublicKey(opts.verifyKey)
		if err != nil {
			app.errorf("Error loading public key: %v\n", err)
			return 2
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	bundle, err := app.loadBundle(bundlePath, store, extraOpts...)
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 2
	}

	switch {
	case opts.verifyKey != "":
		app.printf("Signature: valid (verified with %s)\n", opts.verifyKey)
	case len(bundle.Signature) > 0 && !opts.meta && !opts.effects:
		app.println("Signature: present (unverified)")
	case len(bundle.Signature) == 0 && !opts.meta && !opts.effects:
		app.println("Signature: none")
	}

	if opts.meta {
		app.println("=== Metadata ===")
		enc := json.NewEncoder(app.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(bundle.Recording.Meta)
		app.println()
	}

	if opts.effects {
		app.println("=== Effects ===")
		enc := json.NewEncoder(app.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(bundle.Recording.Effects)
	}

	if !opts.meta && !opts.effects {
		app.println("Use --meta to see metadata or --effects to see the effect log.")
	}
	return 0
}

func newInspectCmd(app *cliApp) *cobra.Command {
	var opts inspectOptions
	cmd := &cobra.Command{
		Use:   "inspect [run.zip]",
		Short: "Inspect bundle metadata and effects",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runInspect(app, opts, args[0]))
		},
	}
	cmd.Flags().BoolVar(&opts.effects, "effects", false, "Print the effect log")
	cmd.Flags().BoolVar(&opts.meta, "meta", false, "Print metadata")
	cmd.Flags().StringVar(&opts.verifyKey, "verify-key", "", "Public key file to verify bundle signature")
	return cmd
}
