package vfs

import (
	"fmt"
	"slices"
	"strings"
)

// FileSpec describes a file entry for bulk bottom-up snapshot construction (NFR-2.1).
type FileSpec struct {
	Path string
	Hash Hash
	Size int64
	Mode uint32
}

type batchNode struct {
	dirs  map[string]*batchNode
	files map[string]Entry
}

func newBatchNode() *batchNode {
	return &batchNode{}
}

// BuildSnapshot constructs a Merkle tree snapshot from a batch of files in a single
// bottom-up pass without retaining intermediate tree objects in store (SRS NFR-2.1).
// Duplicate paths overwrite earlier entries. Every path is validated identically to WriteFile.
func BuildSnapshot(store Store, files []FileSpec) (Snapshot, error) {
	if len(files) == 0 {
		return Snapshot{Root: EmptyTreeHash}, nil
	}
	root := newBatchNode()
	if err := applyBatchToNode(root, files); err != nil {
		return Snapshot{}, err
	}
	h, err := flushBatchNode(store, root)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Root: h}, nil
}

func hydrateBatchNode(store Store, h Hash) (*batchNode, error) {
	n := newBatchNode()
	if h == EmptyTreeHash {
		return n, nil
	}
	t, err := loadTree(store, h)
	if err != nil {
		return nil, err
	}
	for _, e := range t {
		if e.Kind == KindDir {
			child, err := hydrateBatchNode(store, e.Hash)
			if err != nil {
				return nil, err
			}
			if n.dirs == nil {
				n.dirs = make(map[string]*batchNode)
			}
			n.dirs[e.Name] = child
		} else {
			if n.files == nil {
				n.files = make(map[string]Entry)
			}
			n.files[e.Name] = e
		}
	}
	return n, nil
}

func applyBatchToNode(root *batchNode, files []FileSpec) error {
	for _, f := range files {
		if !isValidPath(f.Path) {
			return fmt.Errorf("%w: %q", ErrInvalidPath, f.Path)
		}
		if f.Size < 0 {
			return fmt.Errorf("negative file size for %q", f.Path)
		}
		parts := strings.Split(f.Path, "/")
		cur := root
		for _, dirName := range parts[:len(parts)-1] {
			if cur.files != nil {
				delete(cur.files, dirName)
			}
			if cur.dirs == nil {
				cur.dirs = make(map[string]*batchNode)
			}
			next, ok := cur.dirs[dirName]
			if !ok {
				next = newBatchNode()
				cur.dirs[dirName] = next
			}
			cur = next
		}
		leaf := parts[len(parts)-1]
		if cur.dirs != nil {
			delete(cur.dirs, leaf)
		}
		if cur.files == nil {
			cur.files = make(map[string]Entry)
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		cur.files[leaf] = Entry{
			Name: leaf,
			Kind: KindFile,
			Mode: mode,
			Size: f.Size,
			Hash: f.Hash,
		}
	}
	return nil
}

func flushBatchNode(store Store, n *batchNode) (Hash, error) {
	total := len(n.dirs) + len(n.files)
	if total == 0 {
		return EmptyTreeHash, nil
	}
	tree := make(Tree, 0, total)
	for name, child := range n.dirs {
		ch, err := flushBatchNode(store, child)
		if err != nil {
			return Hash{}, err
		}
		tree = append(tree, Entry{
			Name: name,
			Kind: KindDir,
			Mode: 0o755,
			Size: 0,
			Hash: ch,
		})
	}
	for _, fe := range n.files {
		tree = append(tree, fe)
	}
	slices.SortFunc(tree, func(a, b Entry) int {
		return strings.Compare(a.Name, b.Name)
	})
	return store.Put(tree.Encode())
}
