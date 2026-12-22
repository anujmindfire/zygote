package oci_test

import (
	"archive/tar"
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/source"
	"github.com/mindfiredigital/zygote/source/conformance"
	"github.com/mindfiredigital/zygote/source/oci"
)

type ociFactory struct{}

func (f *ociFactory) Name() string {
	return "oci"
}

func (f *ociFactory) ExpectedTier() source.Tier {
	return source.TierB
}

func (f *ociFactory) Capabilities() conformance.Capabilities {
	return conformance.Capabilities{
		PreservesPermissionsOnLoad:  true,
		PreservesPermissionsOnApply: true,
		SupportsExclusionGlobs:      true,
		SupportsMaxFileSize:         true,
	}
}

func (f *ociFactory) Create(t *testing.T, initialFiles map[string][]byte, opts conformance.Options) (source.Source, conformance.Fixture) {
	t.Helper()
	dir := t.TempDir()

	for rel, content := range initialFiles {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			t.Fatalf("failed to create dir for %s: %v", rel, err)
		}
		perm := os.FileMode(0644)
		if strings.HasSuffix(rel, ".sh") {
			perm = 0755
		}
		if err := os.WriteFile(target, content, perm); err != nil { //nolint:gosec
			t.Fatalf("failed to write %s: %v", rel, err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/containers/c1/json":
			_, _ = w.Write([]byte(`{"Id":"c1"}`))

		case r.Method == http.MethodGet && r.URL.Path == "/containers/c1/archive":
			w.Header().Set("Content-Type", "application/x-tar")
			tw := tar.NewWriter(w)
			_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(dir, p)
				if err != nil || rel == "." {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				tarName := "work/" + filepath.ToSlash(rel)
				if d.IsDir() {
					return tw.WriteHeader(&tar.Header{
						Name:     tarName + "/",
						Mode:     int64(info.Mode().Perm()),
						Typeflag: tar.TypeDir,
					})
				}
				data, err := os.ReadFile(p) //nolint:gosec
				if err != nil {
					return err
				}
				if err := tw.WriteHeader(&tar.Header{
					Name:     tarName,
					Mode:     int64(info.Mode().Perm()),
					Size:     int64(len(data)),
					Typeflag: tar.TypeReg,
				}); err != nil {
					return err
				}
				_, err = tw.Write(data)
				return err
			})
			_ = tw.Close()

		case r.Method == http.MethodPut && r.URL.Path == "/containers/c1/archive":
			tr := tar.NewReader(r.Body)
			for {
				hdr, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if hdr.Typeflag != tar.TypeReg {
					continue
				}
				target := filepath.Join(dir, filepath.FromSlash(hdr.Name))
				if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				data, err := io.ReadAll(tr)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if err := os.WriteFile(target, data, os.FileMode(hdr.Mode).Perm()); err != nil { //nolint:gosec
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	adapter, err := oci.New(context.Background(), "c1", "/work", oci.WithBaseURL(srv.URL), oci.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatalf("failed to create oci adapter: %v", err)
	}

	if opts.MaxFileSize > 0 {
		adapter.MaxFileSize = opts.MaxFileSize
	}
	if opts.ExcludeGlobs != nil {
		adapter.ExcludeGlobs = opts.ExcludeGlobs
	}

	return adapter, &ociFixture{dir: dir}
}

type ociFixture struct {
	dir string
}

func (fix *ociFixture) ReadFile(_ *testing.T, relPath string) ([]byte, error) {
	return os.ReadFile(filepath.Join(fix.dir, filepath.FromSlash(relPath))) //nolint:gosec
}

func (fix *ociFixture) FileExists(_ *testing.T, relPath string) bool {
	_, err := os.Stat(filepath.Join(fix.dir, filepath.FromSlash(relPath)))
	return err == nil
}

func (fix *ociFixture) GetFileMode(_ *testing.T, relPath string) (os.FileMode, error) {
	fi, err := os.Stat(filepath.Join(fix.dir, filepath.FromSlash(relPath)))
	if err != nil {
		return 0, err
	}
	return fi.Mode(), nil
}

func (fix *ociFixture) RootDir() string {
	return fix.dir
}

func (fix *ociFixture) Cleanup() {}

func TestOCI_Conformance(t *testing.T) {
	conformance.RunSuite(t, &ociFactory{})
}
