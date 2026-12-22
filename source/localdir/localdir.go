// Package localdir provides localdir.
package localdir

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mindfiredigital/zygote/source"
	"github.com/mindfiredigital/zygote/vfs"
)

// ErrPathEscape indicates traversal.
var ErrPathEscape = source.ErrPathEscape

// Adapter implements Source.
type Adapter struct {
	Root          string
	MaxFileSize   int64
	ExcludeGlobs  []string
	ExcludedPaths []string
}

// New creates an adapter.
func New(root string) *Adapter {
	return &Adapter{
		Root:         root,
		MaxFileSize:  10 * 1024 * 1024,
		ExcludeGlobs: []string{".git", "node_modules", "__pycache__", "build", "dist"},
	}
}

func (a *Adapter) shouldExclude(name string) bool {
	for _, g := range a.ExcludeGlobs {
		if matched, _ := filepath.Match(g, name); matched {
			return true
		}
	}
	return false
}

// Fidelity declares Tier A fidelity along with the adapter's configured
func (a *Adapter) Fidelity() source.Fidelity {
	limitations := []string{
		"symlinks and non-regular files are excluded (FR-1.10)",
		fmt.Sprintf("files larger than %d bytes are skipped (FR-7.3)", a.MaxFileSize),
	}
	if len(a.ExcludeGlobs) > 0 {
		limitations = append(limitations,
			fmt.Sprintf("paths matching exclude globs are skipped (FR-7.2): %s", strings.Join(a.ExcludeGlobs, ", ")))
	}
	return source.Fidelity{Tier: source.TierA, Limitations: limitations}
}

// Load loads a world using single-pass bottom-up batch snapshot construction (NFR-2.1).
func (a *Adapter) Load(ctx context.Context, w *vfs.World) error {
	a.ExcludedPaths = nil
	var specs []vfs.FileSpec
	store := w.Store()

	err := filepath.WalkDir(a.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if path != a.Root && a.shouldExclude(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if d.IsDir() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		if !info.Mode().IsRegular() {
			a.ExcludedPaths = append(a.ExcludedPaths, path)
			return nil
		}

		if info.Size() > a.MaxFileSize {
			a.ExcludedPaths = append(a.ExcludedPaths, path)
			return nil
		}

		data, err := os.ReadFile(path) //nolint:gosec // path is walked within adapter.Root
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(a.Root, path)
		if err != nil {
			return err
		}

		rel = filepath.ToSlash(rel)

		blobHash, err := store.Put(data)
		if err != nil {
			return err
		}
		specs = append(specs, vfs.FileSpec{
			Path: rel,
			Hash: blobHash,
			Size: int64(len(data)),
			Mode: uint32(info.Mode().Perm()), //nolint:gosec // Perm() returns 9 permission bits
		})
		return nil
	})
	if err != nil {
		return err
	}
	return w.ApplyBatch(specs)
}

// Apply applies a world into a.Root, confining all writes with os.Root and refusing
// any path traversal or symlink escape.
func (a *Adapter) Apply(ctx context.Context, w *vfs.World) (retErr error) {
	absRoot, err := filepath.Abs(a.Root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil { //nolint:gosec // target root directory requested by caller
		return err
	}

	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := root.Close(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()

	return fs.WalkDir(w, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if p == "." || d.IsDir() {
			return nil
		}

		relOS := filepath.FromSlash(p)
		if filepath.IsAbs(relOS) {
			return ErrPathEscape
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return ErrPathEscape
			}
		}

		data, err := fs.ReadFile(w, p)
		if err != nil {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		if dir := filepath.Dir(relOS); dir != "." {
			if err := mkdirAllRoot(root, dir); err != nil {
				return err
			}
		}

		// Refuse overwriting an existing symlink inside root.
		if st, err := root.Lstat(relOS); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return ErrPathEscape
			}
		} else if !os.IsNotExist(err) {
			return ErrPathEscape
		}

		f, err := root.OpenFile(relOS, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return mapRootErr(err)
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	})
}

func mkdirAllRoot(root *os.Root, relDir string) error {
	parts := strings.Split(filepath.ToSlash(relDir), "/")
	curr := ""
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if curr == "" {
			curr = part
		} else {
			curr = filepath.Join(curr, part)
		}
		st, err := root.Lstat(curr)
		if err == nil {
			if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
				return ErrPathEscape
			}
			continue
		}
		if !os.IsNotExist(err) {
			return mapRootErr(err)
		}
		if err := root.Mkdir(curr, 0o755); err != nil {
			return mapRootErr(err)
		}
	}
	return nil
}

func mapRootErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "escapes from parent") || strings.Contains(err.Error(), "path escapes") {
		return ErrPathEscape
	}
	return err
}
