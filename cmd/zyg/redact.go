package main

import (
	"github.com/mindfiredigital/zygote/internal/redact"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
	"github.com/spf13/cobra"
)

type redactOptions struct {
	policy   string
	out      string
	sign     bool
	key      string
	compress bool
	enc      encryptFlags
}

func runRedact(app *cliApp, opts redactOptions, inPath string) int {
	exportOpts, err := opts.enc.exportOptions()
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 3
	}

	store := vfs.NewMemStore()
	bundle, err := app.loadBundle(inPath, store)
	if err != nil {
		app.errorf("Error loading bundle: %v\n", err)
		return 2 // Invalid bundle
	}

	inputEncrypted, _ := trace.IsEncrypted(inPath)

	policy, err := redact.LoadPolicy(opts.policy)
	if err != nil {
		app.errorf("Error loading policy: %v\n", err)
		return 3
	}

	cleanBundle, err := trace.RedactBundle(&bundle, policy)
	if err != nil {
		app.errorf("Redaction failed: %v\n", err)
		return 3
	}

	if opts.sign || opts.key != "" {
		if opts.key == "" {
			app.errorln("Error: --key <private-key-file> is required when --sign is specified")
			return 3
		}
		pk, err := trace.LoadPrivateKey(opts.key)
		if err != nil {
			app.errorf("Error loading private key: %v\n", err)
			return 3
		}
		exportOpts = append(exportOpts, trace.WithSigningKey(pk))
	}

	if opts.compress {
		exportOpts = append(exportOpts, trace.WithCompression(true))
	}

	if err := trace.ExportFile(opts.out, cleanBundle.Store, cleanBundle.Recording, exportOpts...); err != nil {
		app.errorf("Error exporting redacted bundle: %v\n", err)
		return 3
	}

	if inputEncrypted && !opts.enc.encrypt {
		app.errorf("Warning: input bundle was encrypted but %s is not; pass --encrypt to protect it\n", opts.out)
	}

	app.printf("Successfully redacted %s into %s\n", inPath, opts.out)
	return 0
}

func newRedactCmd(app *cliApp) *cobra.Command {
	var opts redactOptions
	cmd := &cobra.Command{
		Use:   "redact [bundle.zip]",
		Short: "Post-process and redact an existing bundle",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runRedact(app, opts, args[0]))
		},
	}
	cmd.Flags().StringVar(&opts.policy, "policy", ".zygote/redact.yaml", "Path to redaction policy")
	opts.enc.register(cmd)
	cmd.Flags().StringVarP(&opts.out, "out", "o", "clean.zip", "Output bundle file")
	cmd.Flags().BoolVar(&opts.sign, "sign", false, "Cryptographically sign bundle with an Ed25519 private key")
	cmd.Flags().StringVar(&opts.key, "key", "", "Path to Ed25519 private key file")
	cmd.Flags().BoolVar(&opts.compress, "compress", false, "Enable Zstandard (zstd) compression for bundle objects (FR-4.10)")
	return cmd
}
