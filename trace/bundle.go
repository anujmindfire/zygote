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

	"github.com/mindfire/zygote/vfs"
	"lukechampine.com/blake3"
)

var (
	// ErrHashMismatch indicates mismatch.
	ErrHashMismatch = errors.New("corrupt bundle: object content does not match its hash filename")
	// ErrMissingObject indicates missing object.
	ErrMissingObject = errors.New("corrupt bundle: recording relies on objects not present in the bundle")
	// ErrPathTraversal indicates a dangerous path entry in bundle.
	ErrPathTraversal = errors.New("corrupt bundle: path traversal detected")
)

// ExportFile writes a highly portable zip bundle containing the Recording manifest
// and all reachable cryptographically hashed vfs objects.
func ExportFile(filename string, store vfs.Store, rec Recording, opts ...ExportOption) error {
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
			return writeZip(w, store, rec, effectObjects, cfg.privKey)
		})
	}

	f, err := os.Create(filename) //nolint:gosec
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck

	return writeZip(f, store, rec, effectObjects, cfg.privKey)
}

// ExportSignedFile writes a zip bundle with an optional detached Ed25519 signature
// over the canonicalized manifest (trace.json per RFC 8785) (FR-4.8, OD-7).
func ExportSignedFile(filename string, store vfs.Store, rec Recording, privKey []byte, opts ...ExportOption) error {
	if len(privKey) > 0 {
		opts = append(append([]ExportOption(nil), opts...), WithSigningKey(privKey))
	}
	return ExportFile(filename, store, rec, opts...)
}

func writeZip(w io.Writer, store vfs.Store, rec Recording, effectObjects map[vfs.Hash][]byte, privKey []byte) error {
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

	// 3. Identify all reachable objects
	var snaps []vfs.Snapshot
	for _, step := range rec.Steps {
		var h vfs.Hash
		hb, err := hex.DecodeString(step.Root)
		if err != nil || len(hb) != 32 {
			continue
		}
		copy(h[:], hb)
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

	// 4. Write objects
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

		objFile, err := zw.Create("objects/" + hex.EncodeToString(hash[:]))
		if err != nil {
			return err
		}
		if _, err := objFile.Write(data); err != nil {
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

func importZip(r *zip.Reader, store vfs.Store, pubKey []byte) (Bundle, error) {
	var rec Recording
	var signature []byte

	// 1. Read objects and verify integrity (FR-4.3)
	for _, f := range r.File {
		if strings.Contains(f.Name, "..") || strings.HasPrefix(f.Name, "/") || strings.HasPrefix(f.Name, "\\") {
			return Bundle{}, ErrPathTraversal
		}
		if f.Name == "signature" {
			rc, err := f.Open()
			if err != nil {
				return Bundle{}, err
			}
			sigBytes, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return Bundle{}, err
			}
			signature = sigBytes
			continue
		}
		if f.Name == "trace.json" {
			rc, err := f.Open()
			if err != nil {
				return Bundle{}, err
			}
			dec := json.NewDecoder(rc)
			err = dec.Decode(&rec)
			_ = rc.Close()
			if err != nil {
				return Bundle{}, err
			}
			if rec.Version != 1 {
				return Bundle{}, fmt.Errorf("unsupported format version: %d", rec.Version)
			}
			continue
		}

		if strings.HasPrefix(f.Name, "objects/") {
			hexName := strings.TrimPrefix(f.Name, "objects/")
			expectedHash, err := hex.DecodeString(hexName)
			if err != nil || len(expectedHash) != 32 {
				continue
			}

			rc, err := f.Open()
			if err != nil {
				return Bundle{}, err
			}
			data, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return Bundle{}, err
			}

			actualHash := blake3.Sum256(data)
			if !bytes.Equal(actualHash[:], expectedHash) {
				return Bundle{}, ErrHashMismatch
			}

			if _, err := store.Put(data); err != nil {
				return Bundle{}, err
			}
		}
	}

	if err := validateEffects(store, rec.Effects); err != nil {
		return Bundle{}, err
	}

	// 2. Validate reachability (FR-4.4)
	for _, step := range rec.Steps {
		var h vfs.Hash
		hb, err := hex.DecodeString(step.Root)
		if err == nil && len(hb) == 32 {
			copy(h[:], hb)
			if err := vfs.Verify(context.Background(), store, vfs.Snapshot{Root: h}); err != nil {
				return Bundle{}, ErrMissingObject
			}
		}
	}

	verified := false
	if len(pubKey) > 0 {
		if len(signature) == 0 {
			return Bundle{Recording: rec, Store: store, Signature: signature}, ErrNoSignature
		}
		if !VerifyManifest(rec, signature, pubKey) {
			return Bundle{Recording: rec, Store: store, Signature: signature}, ErrInvalidSignature
		}
		verified = true
	}

	return Bundle{Recording: rec, Store: store, Signature: signature, Verified: verified}, nil
}
