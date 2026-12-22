package harness

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mindfiredigital/zygote/source"
	"github.com/mindfiredigital/zygote/source/localdir"
	"github.com/mindfiredigital/zygote/vfs"
)

// ExtendedHandler is implemented by handlers that support the full SRS §5.3
// stdio JSON-RPC method set: input, fs.read, fs.write, fs.list, materialise, and done.
type ExtendedHandler interface {
	Input(name string, files map[string][]byte) (*StepResult, error)
	FSRead(path string) ([]byte, error)
	FSWrite(path string, data []byte, mode uint32) error
	FSList(path string) ([]FSEntry, error)
	Materialise(dir string) error
	Done() error
}

// InputParams payload for the "input" JSON-RPC method (SRS §5.3).
type InputParams struct {
	Name  string            `json:"name"`
	Files map[string][]byte `json:"files,omitempty"`
}

// FSReadParams payload for "fs.read".
type FSReadParams struct {
	Path string `json:"path"`
}

// FSReadResult payload for "fs.read".
type FSReadResult struct {
	Data []byte `json:"data"`
}

// FSWriteParams payload for "fs.write".
type FSWriteParams struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
	Mode uint32 `json:"mode,omitempty"`
}

// FSWriteResult payload for "fs.write".
type FSWriteResult struct {
	OK bool `json:"ok"`
}

// FSListParams payload for "fs.list".
type FSListParams struct {
	Path string `json:"path,omitempty"`
}

// FSEntry describes one directory entry returned by "fs.list".
type FSEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
}

// FSListResult payload for "fs.list".
type FSListResult struct {
	Entries []FSEntry `json:"entries"`
}

// MaterialiseParams payload for "materialise".
type MaterialiseParams struct {
	Dir string `json:"dir"`
}

// MaterialiseResult payload for "materialise".
type MaterialiseResult struct {
	OK bool `json:"ok"`
}

// DoneResult payload for "done".
type DoneResult struct {
	OK bool `json:"ok"`
}

func worldFSWrite(w *vfs.World, path string, data []byte, mode uint32) error {
	if mode == 0 {
		mode = 0o644
	}
	return w.WriteFile(path, data, mode)
}

func worldFSList(w *vfs.World, p string) ([]FSEntry, error) {
	if p == "" {
		p = "."
	}
	entries, err := w.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]FSEntry, len(entries))
	for i, e := range entries {
		out[i] = FSEntry{Name: e.Name(), IsDir: e.IsDir()}
	}
	return out, nil
}

func worldMaterialise(w *vfs.World, dir, root string) error {
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("materialise root is not configured: %w", source.ErrPathEscape)
	}
	if dir == "" {
		return errors.New("dir is required")
	}
	if strings.ContainsRune(dir, '\x00') {
		return errors.New("dir contains NUL byte")
	}
	for _, seg := range strings.Split(filepath.ToSlash(dir), "/") {
		if seg == ".." {
			return source.ErrPathEscape
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return fmt.Errorf("resolving materialise root: %w", err)
	}

	var absDir string
	if filepath.IsAbs(dir) {
		absDir = filepath.Clean(dir)
	} else {
		absDir = filepath.Join(absRoot, dir)
	}

	// Check containment against both lexical absRoot and resolved realRoot
	// (handles platforms where temp dirs live under symlinked parents like /var -> /private/var).
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel, err = filepath.Rel(realRoot, absDir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return source.ErrPathEscape
		}
	}

	// Walk every path component inside realRoot and reject any symlink component.
	target := realRoot
	if rel != "." {
		for _, seg := range strings.Split(rel, string(filepath.Separator)) {
			if seg == "" || seg == "." || seg == ".." {
				return source.ErrPathEscape
			}
			target = filepath.Join(target, seg)
			fi, lerr := os.Lstat(target)
			if lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
				return source.ErrPathEscape
			}
		}
	}
	return localdir.New(target).Apply(context.Background(), w)
}

func writeInputFiles(w *vfs.World, files map[string][]byte) error {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := w.WriteFile(p, files[p], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Input loads files into the recorded world and closes a named input step.
func (h *RecordHandler) Input(name string, files map[string][]byte) (*StepResult, error) {
	err := h.r.Input(name, func(w *vfs.World) error {
		return writeInputFiles(w, files)
	})
	if err != nil {
		return nil, err
	}
	root := h.r.World().Snapshot().Root
	hashStr := hex.EncodeToString(root[:])
	return &StepResult{Match: true, Expected: hashStr, Actual: hashStr}, nil
}

// FSRead reads a file from the live world.
func (h *RecordHandler) FSRead(path string) ([]byte, error) {
	return h.r.World().ReadFile(path)
}

// FSWrite writes a file to the live world.
func (h *RecordHandler) FSWrite(path string, data []byte, mode uint32) error {
	return worldFSWrite(h.r.World(), path, data, mode)
}

// FSList lists a directory in the live world.
func (h *RecordHandler) FSList(path string) ([]FSEntry, error) {
	return worldFSList(h.r.World(), path)
}

// Materialise exports the live world to a local directory.
func (h *RecordHandler) Materialise(dir string) error {
	return worldMaterialise(h.r.World(), dir, h.materialiseRoot)
}

// Done cleanly ends the recording session.
func (h *RecordHandler) Done() error {
	return nil
}

// Input restores the recorded input step during replay without applying caller files (FR-3.3).
func (h *ReplayHandler) Input(name string, _ map[string][]byte) (*StepResult, error) {
	chk, err := h.r.Input(name, nil)
	if err != nil {
		return nil, err
	}
	return &StepResult{
		Match:    chk.Match,
		Expected: hex.EncodeToString(chk.Expected.Root[:]),
		Actual:   hex.EncodeToString(chk.Actual.Root[:]),
	}, nil
}

// FSRead reads a file from the replayed world.
func (h *ReplayHandler) FSRead(path string) ([]byte, error) {
	return h.r.World().ReadFile(path)
}

// FSWrite writes a file into the replayed world.
func (h *ReplayHandler) FSWrite(path string, data []byte, mode uint32) error {
	return worldFSWrite(h.r.World(), path, data, mode)
}

// FSList lists a directory in the replayed world.
func (h *ReplayHandler) FSList(path string) ([]FSEntry, error) {
	return worldFSList(h.r.World(), path)
}

// Materialise exports the replayed world to a local directory.
func (h *ReplayHandler) Materialise(dir string) error {
	return worldMaterialise(h.r.World(), dir, h.materialiseRoot)
}

// Done cleanly ends the replay session.
func (h *ReplayHandler) Done() error {
	return nil
}

// Input restores a recorded input step before step K (ignoring caller files, FR-3.3),
// or records a live input step with files after step K (FR-3.2).
func (h *ContinueHandler) Input(name string, files map[string][]byte) (*StepResult, error) {
	chk, err := h.c.Input(name, func(w *vfs.World) error {
		return writeInputFiles(w, files)
	})
	if err != nil {
		return nil, err
	}
	return &StepResult{
		Match:    chk.Match,
		Expected: hex.EncodeToString(chk.Expected.Root[:]),
		Actual:   hex.EncodeToString(chk.Actual.Root[:]),
		Mode:     h.Mode(),
	}, nil
}

// FSRead reads a file from the active continuation world (replayed before K, live after K).
func (h *ContinueHandler) FSRead(path string) ([]byte, error) {
	var data []byte
	err := h.c.WithWorld(func(w *vfs.World) error {
		var rerr error
		data, rerr = w.ReadFile(path)
		return rerr
	})
	return data, err
}

// FSWrite writes a file into the active continuation world (replayed before K, live after K).
func (h *ContinueHandler) FSWrite(path string, data []byte, mode uint32) error {
	return h.c.WithWorld(func(w *vfs.World) error {
		return worldFSWrite(w, path, data, mode)
	})
}

// FSList lists a directory in the active continuation world (replayed before K, live after K).
func (h *ContinueHandler) FSList(path string) ([]FSEntry, error) {
	var entries []FSEntry
	err := h.c.WithWorld(func(w *vfs.World) error {
		var lerr error
		entries, lerr = worldFSList(w, path)
		return lerr
	})
	return entries, err
}

// Materialise exports the active continuation world to a confined local directory (NFR-4.1).
func (h *ContinueHandler) Materialise(dir string) error {
	return h.c.WithWorld(func(w *vfs.World) error {
		return worldMaterialise(w, dir, h.materialiseRoot)
	})
}

// Done cleanly ends the continuation session.
func (h *ContinueHandler) Done() error {
	return nil
}
