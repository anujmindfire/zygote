// Package trace provides trace.
package trace

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mindfiredigital/zygote/internal/compress"
	"github.com/mindfiredigital/zygote/vfs"
)

const (
	maxZipEntries    = 500_000
	maxZipEntryBytes = 64 << 20 // 64 MiB per zip entry
	maxZipTotalBytes = 1 << 30  // 1 GiB total uncompressed bytes per archive
)

var (
	// ErrHashMismatch indicates mismatch.
	ErrHashMismatch = errors.New("corrupt bundle: object content does not match its hash filename")
	// ErrMissingObject indicates missing object.
	ErrMissingObject = errors.New("corrupt bundle: recording relies on objects not present in the bundle")
	// ErrPathTraversal indicates a dangerous path entry in bundle.
	ErrPathTraversal = errors.New("corrupt bundle: path traversal detected")
	// ErrMissingManifest indicates a bundle archive without trace.json.
	ErrMissingManifest = errors.New("corrupt bundle: missing trace.json")
	// ErrInvalidObjectName indicates an objects/ entry not named by a 64-character lowercase BLAKE3 hex hash.
	ErrInvalidObjectName = errors.New("corrupt bundle: invalid object entry name")
	// ErrInvalidStepRoot indicates a step whose root hash is empty or malformed.
	ErrInvalidStepRoot = errors.New("corrupt bundle: malformed step root hash")
	// ErrBundleTooLarge indicates a bundle exceeds safe entry count or uncompressed size limits.
	ErrBundleTooLarge = errors.New("corrupt bundle: archive exceeds safety limits")
	// ErrUnsupportedHashAlgorithm indicates a bundle declares a hash algorithm other than blake3.
	ErrUnsupportedHashAlgorithm = errors.New("corrupt bundle: unsupported hash algorithm")
)

func validateHashAlgorithm(alg string) error {
	if alg == "" || alg == "blake3" {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrUnsupportedHashAlgorithm, alg)
}

// ExportOptions specifies configuration options for exporting a bundle.
type ExportOptions struct {
	PrivateKey []byte // Detached Ed25519 private signing key (FR-4.8, OD-7)
	Compress   bool   // Enable Zstandard compression for objects inside the bundle (FR-4.10)
}

// ExportFile writes a highly portable zip bundle containing the Recording manifest
// and all reachable cryptographically hashed vfs objects.
func ExportFile(filename string, store vfs.Store, rec Recording, opts ...ExportOption) (retErr error) {
	var cfg exportConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	recipients, err := cfg.ageRecipients()
	if err != nil {
		return err
	}
	effects, effectObjects, err := spillEffects(store, rec.Effects, cfg.limit())
	if err != nil {
		return err
	}
	rec.Effects = effects

	if cfg.encrypt {
		return writeEncrypted(filename, recipients, func(w io.Writer) error {
			return writeZip(w, store, rec, effectObjects, cfg.privKey, cfg.compress)
		})
	}

	f, err := os.Create(filename) //nolint:gosec // caller-supplied bundle output path
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()

	return writeZip(f, store, rec, effectObjects, cfg.privKey, cfg.compress)
}

// ExportSignedFile writes a zip bundle with an optional detached Ed25519 signature
// over the canonicalized manifest (trace.json per RFC 8785) (FR-4.8, OD-7).
func ExportSignedFile(filename string, store vfs.Store, rec Recording, privKey []byte, opts ...ExportOption) error {
	if len(privKey) > 0 {
		opts = append(append([]ExportOption(nil), opts...), WithSigningKey(privKey))
	}
	return ExportFile(filename, store, rec, opts...)
}

// ExportBundle writes a zip bundle with configurable signature and compression options (FR-4.8, FR-4.10).
func ExportBundle(filename string, store vfs.Store, rec Recording, opts ExportOptions, extra ...ExportOption) error {
	allOpts := append([]ExportOption(nil), extra...)
	if len(opts.PrivateKey) > 0 {
		allOpts = append(allOpts, WithSigningKey(opts.PrivateKey))
	}
	if opts.Compress {
		allOpts = append(allOpts, WithCompression(true))
	}
	return ExportFile(filename, store, rec, allOpts...)
}

func writeZip(w io.Writer, store vfs.Store, rec Recording, effectObjects map[vfs.Hash][]byte, privKey []byte, useCompress bool) error {
	zw := zip.NewWriter(w)

	// 1. Write canonical JSON manifest
	manifestFile, err := zw.Create("trace.json")
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if _, err := manifestFile.Write(b); err != nil {
		return err
	}

	// 2. If private key provided, sign canonical manifest and write "signature" entry
	if len(privKey) > 0 {
		sig, err := SignManifest(rec, privKey)
		if err != nil {
			return fmt.Errorf("signing manifest: %w", err)
		}
		sigFile, err := zw.Create("signature")
		if err != nil {
			return err
		}
		if _, err := sigFile.Write(sig); err != nil {
			return err
		}
	}

	// 3. Identify all reachable objects (including nested child steps)
	allSteps := rec.AllSteps()
	snaps := make([]vfs.Snapshot, 0, len(allSteps))
	for _, step := range allSteps {
		h, err := decodeStepRoot(step.Root)
		if err != nil {
			return fmt.Errorf("%w: step %d (%s)", err, step.N, step.Name)
		}
		snaps = append(snaps, vfs.Snapshot{Root: h})
	}

	reachable, err := vfs.Reachable(context.Background(), store, snaps)
	if err != nil {
		return err
	}

	for hash := range effectObjects {
		reachable[hash] = struct{}{}
	}
	hashes := make([]vfs.Hash, 0, len(reachable))
	for hash := range reachable {
		hashes = append(hashes, hash)
	}
	slices.SortFunc(hashes, func(a, b vfs.Hash) int { return bytes.Compare(a[:], b[:]) })

	// 4. Write objects (optionally compressed with Zstandard)
	for _, hash := range hashes {
		if hash == vfs.EmptyTreeHash {
			continue
		}
		data, ok := effectObjects[hash]
		if !ok {
			data, ok = store.Get(hash)
		}
		if !ok {
			return fmt.Errorf("missing object in store: %x", hash)
		}

		payload := data
		method := uint16(zip.Deflate)

		if useCompress {
			compressed := compress.Compress(data)
			if len(compressed) < len(data) {
				payload = compressed
				method = zip.Store // Already compressed with zstd, store directly without redundant deflate
			}
		}

		header := &zip.FileHeader{
			Name:   "objects/" + hex.EncodeToString(hash[:]),
			Method: method,
		}
		objFile, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := objFile.Write(payload); err != nil {
			return err
		}
	}

	return zw.Close()
}

// ImportFile reads a zip bundle, cryptographically validates every object's
// integrity, and ensures the manifest is fully loadable before returning it.
func ImportFile(filename string, store vfs.Store, opts ...ImportOption) (Bundle, error) {
	var cfg importConfig
	for _, opt := range opts {
		opt(&cfg)
	}

	zr, err := openZipFile(filename, cfg)
	if err != nil {
		return Bundle{}, err
	}
	if f := findEntry(zr, runsIndexName); f != nil {
		return Bundle{}, multiRunError(f)
	}
	return importZip(zr, store, cfg.pubKey)
}

// ImportBytes reads a single-run bundle from an in-memory byte slice, enforcing
// the same archive size limits, optional age decryption, Ed25519 signature
// verification, object hash validation, and reachability checks as ImportFile.
func ImportBytes(data []byte, store vfs.Store, opts ...ImportOption) (Bundle, error) {
	var cfg importConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	zr, err := openZipBytes(data, cfg)
	if err != nil {
		return Bundle{}, err
	}
	if f := findEntry(zr, runsIndexName); f != nil {
		return Bundle{}, multiRunError(f)
	}
	return importZip(zr, store, cfg.pubKey)
}

// ImportVerifiedFile reads a zip bundle, cryptographically validates every object's
// integrity, checks reachability, and optionally verifies the detached Ed25519 signature
// against the provided public key (if pubKey is non-empty).
// If pubKey is provided and the bundle has no signature, ErrNoSignature is returned.
// If pubKey is provided and the signature does not match, ErrInvalidSignature is returned.
func ImportVerifiedFile(filename string, store vfs.Store, pubKey []byte, opts ...ImportOption) (Bundle, error) {
	if len(pubKey) > 0 {
		opts = append(append([]ImportOption(nil), opts...), WithVerifyKey(pubKey))
	}
	return ImportFile(filename, store, opts...)
}

func readAndStoreObject(f *zip.File, want vfs.Hash, remaining *int64, store vfs.Store) error {
	raw, err := readEntryLimited(f, remaining)
	if err != nil {
		return err
	}
	data := raw
	hashVerified := false
	if compress.IsCompressed(raw) {
		if decompressed, err := compress.Decompress(raw); err == nil {
			extra := int64(len(decompressed)) - int64(len(raw))
			if extra > 0 {
				if extra > *remaining {
					return ErrBundleTooLarge
				}
				*remaining -= extra
			}
			if hashBytes(decompressed) == want {
				data = decompressed
				hashVerified = true
			}
		}
	}
	if !hashVerified && hashBytes(data) != want {
		return ErrHashMismatch
	}
	_, err = store.Put(data)
	return err
}

func decodeStepRoot(root string) (vfs.Hash, error) {
	h, err := vfs.ParseHash(root)
	if err != nil {
		return vfs.Hash{}, ErrInvalidStepRoot
	}
	return h, nil
}

// isSafeZipPath validates a zip entry name by path segments rather than substrings,
// allowing legitimate names like "notes/a..b.txt" while rejecting "..", ".", empty segments,
// leading slashes, and backslashes.
func isSafeZipPath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, '\\') {
		return false
	}
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func readEntryLimited(f *zip.File, remaining *int64) ([]byte, error) {
	limit := int64(maxZipEntryBytes)
	if *remaining < limit {
		limit = *remaining
	}
	if limit < 0 || f.UncompressedSize64 > uint64(limit) {
		return nil, ErrBundleTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close() //nolint:errcheck // read-only zip entry stream

	// Pre-size buffer from header hint (capped at 1 MiB so forged headers cannot pre-allocate huge buffers).
	const maxInitialCap = 1 << 20
	initCap := int(min(f.UncompressedSize64, maxInitialCap)) //nolint:gosec // bounded to maxInitialCap (1 MiB)
	var buf bytes.Buffer
	if initCap > 0 {
		buf.Grow(initCap)
	}
	n, err := io.Copy(&buf, io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, ErrBundleTooLarge
	}
	*remaining -= n
	return buf.Bytes(), nil
}

func importZip(r *zip.Reader, store vfs.Store, pubKey []byte) (Bundle, error) {
	if len(r.File) > maxZipEntries {
		return Bundle{}, ErrBundleTooLarge
	}

	type objectEntry struct {
		file *zip.File
		hash vfs.Hash
	}

	var rec Recording
	var signature []byte
	var hasManifest bool
	var objectFiles []objectEntry
	remaining := int64(maxZipTotalBytes)
	seen := make(map[string]struct{}, len(r.File))

	var manifestBytes []byte

	// Pass 1: validate entry names/paths and read manifest + signature without mutating store.
	for _, f := range r.File {
		if !isSafeZipPath(f.Name) {
			return Bundle{}, ErrPathTraversal
		}
		if _, dup := seen[f.Name]; dup {
			return Bundle{}, fmt.Errorf("corrupt bundle: duplicate entry %q", f.Name)
		}
		seen[f.Name] = struct{}{}

		switch {
		case f.Name == "signature":
			sigBytes, err := readEntryLimited(f, &remaining)
			if err != nil {
				return Bundle{}, err
			}
			signature = sigBytes
		case f.Name == "trace.json":
			mb, err := readEntryLimited(f, &remaining)
			if err != nil {
				return Bundle{}, err
			}
			dec := json.NewDecoder(bytes.NewReader(mb))
			if err := dec.Decode(&rec); err != nil {
				return Bundle{}, err
			}
			if err := dec.Decode(&struct{}{}); err != io.EOF {
				return Bundle{}, errors.New("corrupt bundle: trailing data in trace.json")
			}
			if rec.Version != 1 {
				return Bundle{}, fmt.Errorf("unsupported format version: %d", rec.Version)
			}
			if err := validateHashAlgorithm(rec.HashAlgorithm); err != nil {
				return Bundle{}, err
			}
			manifestBytes = mb
			hasManifest = true
		case strings.HasPrefix(f.Name, "objects/"):
			if f.Name == "objects/" && f.FileInfo().IsDir() {
				continue
			}
			hexName := strings.TrimPrefix(f.Name, "objects/")
			expectedHash, ok := isObjectName(hexName)
			if !ok {
				return Bundle{}, fmt.Errorf("%w: %s", ErrInvalidObjectName, f.Name)
			}
			objectFiles = append(objectFiles, objectEntry{file: f, hash: expectedHash})
		}
	}

	if !hasManifest {
		return Bundle{}, ErrMissingManifest
	}

	// Verify signature over raw manifest JSON AST before storing any objects into store.
	verified := false
	if len(pubKey) > 0 {
		if len(signature) == 0 {
			return Bundle{}, ErrNoSignature
		}
		if !VerifyManifestBytes(manifestBytes, signature, pubKey) {
			return Bundle{}, ErrInvalidSignature
		}
		verified = true
	}

	// Pass 2: verify each object's BLAKE3 digest and store it (FR-4.3).
	for _, obj := range objectFiles {
		if err := readAndStoreObject(obj.file, obj.hash, &remaining, store); err != nil {
			return Bundle{}, err
		}
	}

	// Pass 3: validate effects and reachability for all steps including nested steps (FR-4.4).
	if err := checkRun(store, rec); err != nil {
		return Bundle{}, err
	}

	return Bundle{Recording: rec, Store: store, Signature: signature, Verified: verified}, nil
}
