package daytona_test

import (
	"context"
	"errors"
	"testing"

	"github.com/daytona/clients/sdk-go/pkg/types"
	"github.com/mindfiredigital/zygote/source/daytona"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestTarget_RefusesEscape(t *testing.T) {
	// Traversal entry names returned by sandbox listing must be refused with ErrPathEscape.
	for _, rel := range []string{"../escaped.txt", "a/../../etc/passwd", "../work2/x"} {
		a := daytona.NewWithFileSystem(badFS{
			entries: []*types.FileInfo{{Name: rel, IsDirectory: false, Size: 3}},
		}, "/work")
		if err := a.Load(context.Background(), vfs.NewWorld(vfs.NewMemStore())); !errors.Is(err, daytona.ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape for %q, got %v", rel, err)
		}
	}

	// Valid path succeeds under /work.
	fs := newFakeFS()
	a := daytona.NewWithFileSystem(fs, "/work")
	w := vfs.NewWorld(vfs.NewMemStore())
	if err := w.WriteFile("sub/ok.txt", []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Apply(context.Background(), w); err != nil {
		t.Fatalf("Apply valid path failed: %v", err)
	}
	if string(fs.files["/work/sub/ok.txt"]) != "ok" {
		t.Fatalf("unexpected file content %q", fs.files["/work/sub/ok.txt"])
	}
}
