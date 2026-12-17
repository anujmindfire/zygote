// Package vfs provides vfs.
package vfs

// Diff compares two world snapshots and returns a list of changes.
// It performs an O(diff) comparison by skipping subtrees with identical hashes
// and memoizing repeated (from, to) tree pairs across shared DAG nodes.
func Diff(s Store, from, to Snapshot) ([]Change, error) {
	if from.Root == to.Root {
		return nil, nil
	}
	memo := make(map[[2]Hash][]Change)
	return diffTree(s, "", from.Root, to.Root, memo)
}

func prefixChanges(prefix string, rel []Change) []Change {
	if prefix == "" {
		out := make([]Change, len(rel))
		copy(out, rel)
		return out
	}
	out := make([]Change, len(rel))
	for i, c := range rel {
		c.Path = prefix + "/" + c.Path
		out[i] = c
	}
	return out
}

func diffTree(s Store, prefix string, fromHash, toHash Hash, memo map[[2]Hash][]Change) ([]Change, error) {
	if fromHash == toHash {
		return nil, nil // hashes match, subtree is identical
	}

	key := [2]Hash{fromHash, toHash}
	if cached, ok := memo[key]; ok {
		return prefixChanges(prefix, cached), nil
	}

	var relChanges []Change

	fromTree, err := loadTree(s, fromHash)
	if err != nil {
		return nil, err
	}
	toTree, err := loadTree(s, toHash)
	if err != nil {
		return nil, err
	}

	// Both trees are canonically sorted by Name; use a two-pointer merge for
	// deterministic output ordering and zero map allocations.
	i, j := 0, 0
	for i < len(fromTree) && j < len(toTree) {
		fe := fromTree[i]
		te := toTree[j]
		switch {
		case fe.Name < te.Name:
			delChanges, err := walkAndMark(s, fe.Name, fe, Deleted)
			if err != nil {
				return nil, err
			}
			relChanges = append(relChanges, delChanges...)
			i++
		case fe.Name > te.Name:
			addChanges, err := walkAndMark(s, te.Name, te, Added)
			if err != nil {
				return nil, err
			}
			relChanges = append(relChanges, addChanges...)
			j++
		default:
			if fe.Kind != te.Kind {
				// Directory <-> file transition: emit deletes for old subtree/file and adds for new.
				delChanges, err := walkAndMark(s, fe.Name, fe, Deleted)
				if err != nil {
					return nil, err
				}
				addChanges, err := walkAndMark(s, te.Name, te, Added)
				if err != nil {
					return nil, err
				}
				relChanges = append(relChanges, delChanges...)
				relChanges = append(relChanges, addChanges...)
			} else if fe.Hash != te.Hash || fe.Mode != te.Mode {
				if fe.Kind == KindDir {
					subChanges, err := diffTree(s, fe.Name, fe.Hash, te.Hash, memo)
					if err != nil {
						return nil, err
					}
					relChanges = append(relChanges, subChanges...)
				} else {
					relChanges = append(relChanges, Change{
						Path: fe.Name,
						Kind: Modified,
						From: fe.Hash,
						To:   te.Hash,
					})
				}
			}
			i++
			j++
		}
	}
	for ; i < len(fromTree); i++ {
		fe := fromTree[i]
		delChanges, err := walkAndMark(s, fe.Name, fe, Deleted)
		if err != nil {
			return nil, err
		}
		relChanges = append(relChanges, delChanges...)
	}
	for ; j < len(toTree); j++ {
		te := toTree[j]
		addChanges, err := walkAndMark(s, te.Name, te, Added)
		if err != nil {
			return nil, err
		}
		relChanges = append(relChanges, addChanges...)
	}

	memo[key] = relChanges
	return prefixChanges(prefix, relChanges), nil
}

func walkAndMark(s Store, path string, e Entry, kind ChangeKind) ([]Change, error) {
	if e.Kind == KindFile {
		change := Change{
			Path: path,
			Kind: kind,
		}
		if kind == Added {
			change.To = e.Hash
		} else {
			change.From = e.Hash
		}
		return []Change{change}, nil
	}

	t, err := loadTree(s, e.Hash)
	if err != nil {
		return nil, err
	}

	var changes []Change
	for _, subE := range t {
		subPath := path + "/" + subE.Name
		subChanges, err := walkAndMark(s, subPath, subE, kind)
		if err != nil {
			return nil, err
		}
		changes = append(changes, subChanges...)
	}
	return changes, nil
}

func loadTree(s Store, h Hash) (Tree, error) {
	if h == EmptyTreeHash {
		return Tree{}, nil
	}
	b, ok := s.Get(h)
	if !ok {
		// Should we return error or just say not found?
		return nil, ErrNotFound
	}
	return DecodeTree(b)
}
