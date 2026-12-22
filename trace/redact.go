package trace

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"maps"
	"path"

	"github.com/mindfiredigital/zygote/internal/redact"
	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/vfs"
	"lukechampine.com/blake3"
)

func hashBytes(b []byte) vfs.Hash {
	h := blake3.Sum256(b)
	return vfs.Hash(h)
}

type redactMemoKey struct {
	hash vfs.Hash
	path string
}

// RedactBundle takes an input bundle and applies the policy. It returns a new
// bundle with all redactions applied and VFS hashes re-derived.
func RedactBundle(in *Bundle, policy *redact.Policy) (*Bundle, error) {
	eng, err := redact.NewEngine(policy)
	if err != nil {
		return nil, err
	}

	outStore := vfs.NewMemStore()
	hasRawPrompts := false
	var newEffects []journal.Entry

	for i, entry := range in.Recording.Effects {
		value, err := checkEffect(in.Store, entry)
		if err != nil {
			return nil, fmt.Errorf("redaction failed (fail-closed): %w", err)
		}

		res, err := eng.Process(fmt.Sprintf("effect-%d", i), value)
		if err != nil {
			return nil, err
		}

		if entry.Op == "model" && !res.DigestOnly {
			hasRawPrompts = true
		}

		newEntry := entry
		newEntry.ValueRef = ""
		newEntry.ValueSize = 0
		if res.DigestOnly {
			h := hashBytes(value)
			newEntry.Value = []byte(hex.EncodeToString(h[:]))
			newEntry.Chunks = nil
		} else {
			newEntry.Value = res.Content
			if !bytes.Equal(res.Content, value) {
				newEntry.Chunks = nil
			}
		}
		newEffects = append(newEffects, newEntry)
	}

	cdcCfg := vfs.DefaultCDCConfig()
	memo := make(map[redactMemoKey]vfs.Hash)

	var redactTree func(hash vfs.Hash, currentPath string) (vfs.Hash, error)
	redactTree = func(hash vfs.Hash, currentPath string) (vfs.Hash, error) {
		if hash == vfs.EmptyTreeHash {
			return vfs.EmptyTreeHash, nil
		}
		mk := redactMemoKey{hash: hash, path: currentPath}
		if newH, ok := memo[mk]; ok {
			return newH, nil
		}

		obj, ok := in.Store.Get(hash)
		if !ok {
			return vfs.Hash{}, fmt.Errorf("object not found: %x", hash[:])
		}

		tree, err := vfs.DecodeTree(obj)
		if err != nil {
			return vfs.Hash{}, err
		}

		var newTree vfs.Tree
		for _, entry := range tree {
			fullPath := entry.Name
			if currentPath != "" {
				fullPath = path.Join(currentPath, entry.Name)
			}
			if entry.Kind == vfs.KindDir {
				newDirHash, err := redactTree(entry.Hash, fullPath)
				if err != nil {
					return vfs.Hash{}, err
				}
				newEntry := entry
				newEntry.Hash = newDirHash
				newTree = append(newTree, newEntry)
			} else {
				rawBlob, ok := in.Store.Get(entry.Hash)
				if !ok {
					return vfs.Hash{}, fmt.Errorf("file object not found: %x", entry.Hash[:])
				}
				_, wasChunked := vfs.DecodeChunkManifest(rawBlob)
				fileBytes := rawBlob
				if wasChunked {
					fileBytes, err = vfs.ReadChunked(in.Store, entry.Hash)
					if err != nil {
						return vfs.Hash{}, fmt.Errorf("reading file object %x: %w", entry.Hash[:], err)
					}
				}

				res, err := eng.Process(fullPath, fileBytes)
				if err != nil {
					return vfs.Hash{}, err
				}

				var newBytes []byte
				if res.DigestOnly {
					h := hashBytes(fileBytes)
					newBytes = []byte(hex.EncodeToString(h[:]))
				} else {
					newBytes = res.Content
				}

				var newFileHash vfs.Hash
				if wasChunked && len(newBytes) >= cdcCfg.Threshold {
					newFileHash, _, err = vfs.StoreChunked(outStore, newBytes, cdcCfg)
				} else {
					newFileHash, err = outStore.Put(newBytes)
				}
				if err != nil {
					return vfs.Hash{}, err
				}

				newEntry := entry
				newEntry.Hash = newFileHash
				newEntry.Size = int64(len(newBytes))
				newTree = append(newTree, newEntry)
			}
		}

		newTree.Sort()
		encoded := newTree.Encode()
		newRootHash, err := outStore.Put(encoded)
		if err != nil {
			return vfs.Hash{}, err
		}

		memo[mk] = newRootHash
		return newRootHash, nil
	}

	var redactStep func(step Step) (Step, error)
	redactStep = func(step Step) (Step, error) {
		oldRoot, err := vfs.ParseHash(step.Root)
		if err != nil {
			return Step{}, fmt.Errorf("invalid root hash hex: %s", step.Root)
		}

		newRoot, err := redactTree(oldRoot, "")
		if err != nil {
			return Step{}, err
		}

		newStep := step
		newStep.Root = hex.EncodeToString(newRoot[:])
		if step.Metadata != nil {
			newStep.Metadata = maps.Clone(step.Metadata)
		}
		if len(step.Children) > 0 {
			newChildren := make([]Step, len(step.Children))
			for i, child := range step.Children {
				rc, err := redactStep(child)
				if err != nil {
					return Step{}, err
				}
				newChildren[i] = rc
			}
			newStep.Children = newChildren
		}
		return newStep, nil
	}

	newSteps := make([]Step, 0, len(in.Recording.Steps))
	for _, step := range in.Recording.Steps {
		rs, err := redactStep(step)
		if err != nil {
			return nil, err
		}
		newSteps = append(newSteps, rs)
	}

	var newFidelity *Fidelity
	if f := in.Recording.Fidelity; f != nil {
		newFidelity = &Fidelity{Tier: f.Tier}
		if f.Limitations != nil {
			newFidelity.Limitations = append([]string{}, f.Limitations...)
		}
	}

	var newMeta map[string]string
	if in.Recording.Meta != nil {
		newMeta = maps.Clone(in.Recording.Meta)
	}

	redactionApplied := in.Recording.RedactionApplied
	if redactionApplied == "" {
		redactionApplied = "policy"
	}

	out := &Bundle{
		Recording: Recording{
			Version:          in.Recording.Version,
			HashAlgorithm:    in.Recording.HashAlgorithm,
			Producer:         in.Recording.Producer,
			RedactionApplied: redactionApplied,
			Fidelity:         newFidelity,
			Meta:             newMeta,
			Steps:            newSteps,
			Effects:          newEffects,
			HasRawPrompts:    hasRawPrompts,
		},
		Store: outStore,
	}
	return out, nil
}
