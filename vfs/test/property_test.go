package vfs_test

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"math/rand"
	"slices"
	"sync"
	"testing"

	"github.com/mindfiredigital/zygote/vfs"
)

func naiveWalkFiles(t *testing.T, w *vfs.World) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	err := fs.WalkDir(w, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := w.ReadFile(p)
		if err != nil {
			return err
		}
		files[p] = data
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
	return files
}

// TestDiffAgainstNaiveOracleProperty verifies SRS §11.1:
// vfs.Diff matches a naive full-walk oracle across randomized trees and mutations.
func TestDiffAgainstNaiveOracleProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(12345)) //nolint:gosec
	paths := []string{
		"a.txt", "b.txt", "dir1/x.go", "dir1/y.go",
		"dir1/sub/deep.txt", "dir2/k.json", "dir2/m.json", "dir3/z.md",
	}

	for trial := 0; trial < 20; trial++ {
		store := vfs.NewMemStore()
		w1 := vfs.NewWorld(store)
		for _, p := range paths {
			if rng.Intn(2) == 0 {
				if err := w1.WriteFile(p, []byte(fmt.Sprintf("v1-%d-%d", trial, rng.Intn(10))), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		snap1 := w1.Snapshot()

		w2 := vfs.Fork(store, snap1)
		for _, p := range paths {
			switch rng.Intn(4) {
			case 0: // write/modify
				if err := w2.WriteFile(p, []byte(fmt.Sprintf("v2-%d-%d", trial, rng.Intn(10))), 0o644); err != nil {
					t.Fatal(err)
				}
			case 1: // remove if exists
				_ = w2.Remove(p)
			}
		}
		snap2 := w2.Snapshot()

		got, err := vfs.Diff(store, snap1, snap2)
		if err != nil {
			t.Fatalf("trial %d: Diff: %v", trial, err)
		}
		slices.SortFunc(got, func(a, b vfs.Change) int { return cmp.Compare(a.Path, b.Path) })

		// Build expected diff via naive full-walk oracle.
		f1 := naiveWalkFiles(t, vfs.Fork(store, snap1))
		f2 := naiveWalkFiles(t, vfs.Fork(store, snap2))
		var want []vfs.Change
		for p, b1 := range f1 {
			if b2, ok := f2[p]; !ok {
				want = append(want, vfs.Change{Path: p, Kind: vfs.Deleted})
			} else if !bytes.Equal(b1, b2) {
				want = append(want, vfs.Change{Path: p, Kind: vfs.Modified})
			}
		}
		for p := range f2 {
			if _, ok := f1[p]; !ok {
				want = append(want, vfs.Change{Path: p, Kind: vfs.Added})
			}
		}
		slices.SortFunc(want, func(a, b vfs.Change) int { return cmp.Compare(a.Path, b.Path) })

		if len(got) != len(want) {
			t.Fatalf("trial %d: diff len %d (%+v), want %d (%+v)", trial, len(got), got, len(want), want)
		}
		for i := range want {
			if got[i].Path != want[i].Path || got[i].Kind != want[i].Kind {
				t.Fatalf("trial %d: diff[%d] = (%s, %v), want (%s, %v)", trial, i, got[i].Path, got[i].Kind, want[i].Path, want[i].Kind)
			}
		}
	}
}

// TestSnapshotWriteOrderInvarianceProperty verifies SRS §11.1 / FR-1.2:
// identical content produces an identical 32-byte root hash under any write order.
func TestSnapshotWriteOrderInvarianceProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(99)) //nolint:gosec
	type kv struct {
		path string
		data []byte
	}
	items := make([]kv, 50)
	for i := range items {
		items[i] = kv{
			path: fmt.Sprintf("d%d/f%02d.txt", i%5, i),
			data: []byte(fmt.Sprintf("payload-%d", i)),
		}
	}

	var ref vfs.Hash
	for perm := 0; perm < 5; perm++ {
		order := append([]kv(nil), items...)
		rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })

		store := vfs.NewMemStore()
		w := vfs.NewWorld(store)
		for _, it := range order {
			if err := w.WriteFile(it.path, it.data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h := w.Snapshot().Root
		if perm == 0 {
			ref = h
		} else if h != ref {
			t.Fatalf("perm %d: root hash %x != reference %x", perm, h, ref)
		}
	}
}

// TestThousandConcurrentForks verifies SRS NFR-2.3:
// 1,000 concurrent forks of one snapshot in one process remain isolated and race-free.
func TestThousandConcurrentForks(t *testing.T) {
	store := vfs.NewMemStore()
	base := vfs.NewWorld(store)
	if err := base.WriteFile("shared.txt", []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := base.Snapshot()

	const forks = 1000
	var wg sync.WaitGroup
	wg.Add(forks)
	errs := make(chan error, forks)

	for i := 0; i < forks; i++ {
		go func(id int) {
			defer wg.Done()
			fw := vfs.Fork(store, snap)
			want := fmt.Sprintf("fork-%d", id)
			if err := fw.WriteFile("local.txt", []byte(want), 0o644); err != nil {
				errs <- err
				return
			}
			got, err := fw.ReadFile("local.txt")
			if err != nil || string(got) != want {
				errs <- fmt.Errorf("fork %d: got (%q, %v), want %q", id, got, err, want)
				return
			}
			shared, err := fw.ReadFile("shared.txt")
			if err != nil || string(shared) != "base" {
				errs <- fmt.Errorf("fork %d: shared = (%q, %v)", id, shared, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
