package harness_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestExtendedHarnessMethodsRecordAndReplay(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	matDir := t.TempDir()

	// Record session exercising all 6 SRS §5.3 methods:
	// input, fs.read, fs.write, fs.list, materialise, effect, step, done.
	recordFrames := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
		`{"jsonrpc":"2.0","id":2,"method":"input","params":{"name":"checkout","files":{"a.txt":"aW5pdA=="}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"fs.read","params":{"path":"a.txt"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"effect","params":{"op":"model","key":"k1","value":"b2s="}}`,
		`{"jsonrpc":"2.0","id":5,"method":"fs.write","params":{"path":"out.txt","data":"b2s="}}`,
		`{"jsonrpc":"2.0","id":6,"method":"fs.list","params":{"path":"."}}`,
		`{"jsonrpc":"2.0","id":7,"method":"materialise","params":{"dir":` + mustJSONString(t, matDir) + `}}`,
		`{"jsonrpc":"2.0","id":8,"method":"step","params":{"name":"done-step"}}`,
		`{"jsonrpc":"2.0","id":9,"method":"done","params":{}}`,
		`{"jsonrpc":"2.0","id":10,"method":"step","params":{"name":"never-reached"}}`,
	}, "\n") + "\n"

	var recOut bytes.Buffer
	recHandler := harness.NewRecordHandler(rec)
	recHandler.SetMaterialiseRoot(matDir)
	srv := harness.NewServer(strings.NewReader(recordFrames), &recOut, recHandler)
	if err := srv.Serve(); err != nil {
		t.Fatalf("record Serve: %v", err)
	}

	// Verify done terminated before id=10 and materialise wrote out.txt to disk.
	lines := strings.Split(strings.TrimSpace(recOut.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("expected 9 responses (stopped at done), got %d:\n%s", len(lines), recOut.String())
	}
	diskBytes, err := os.ReadFile(filepath.Join(matDir, "out.txt")) //nolint:gosec // test reads file materialized in t.TempDir()
	if err != nil || string(diskBytes) != "ok" {
		t.Fatalf("materialised out.txt = (%q, %v), want (ok, nil)", diskBytes, err)
	}

	// Replay session: input supplies different files ("ignored") which must NOT overwrite recorded input (FR-3.3).
	bundlePath := filepath.Join(t.TempDir(), "ext.zip")
	if err := trace.ExportFile(bundlePath, store, rec.Recording()); err != nil {
		t.Fatal(err)
	}
	repStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile(bundlePath, repStore)
	if err != nil {
		t.Fatal(err)
	}
	rr, err := trace.Replay(repStore, &bundle)
	if err != nil {
		t.Fatal(err)
	}

	replayMatDir := t.TempDir()
	replayFrames := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
		`{"jsonrpc":"2.0","id":2,"method":"input","params":{"name":"checkout","files":{"a.txt":"aWdub3JlZA=="}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"fs.read","params":{"path":"a.txt"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"effect","params":{"op":"model","key":"k1"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"fs.write","params":{"path":"out.txt","data":"b2s="}}`,
		`{"jsonrpc":"2.0","id":6,"method":"fs.list","params":{"path":"."}}`,
		`{"jsonrpc":"2.0","id":7,"method":"materialise","params":{"dir":` + mustJSONString(t, replayMatDir) + `}}`,
		`{"jsonrpc":"2.0","id":8,"method":"step","params":{"name":"done-step"}}`,
		`{"jsonrpc":"2.0","id":9,"method":"done","params":{}}`,
	}, "\n") + "\n"

	var repOut bytes.Buffer
	repHandler := harness.NewReplayHandler(rr)
	repHandler.SetMaterialiseRoot(replayMatDir)
	repSrv := harness.NewServer(strings.NewReader(replayFrames), &repOut, repHandler)
	if err := repSrv.Serve(); err != nil {
		t.Fatalf("replay Serve: %v", err)
	}

	// Verify fs.read during replay returned the recorded input "init" (aW5pdA==), NOT "ignored".
	repLines := strings.Split(strings.TrimSpace(repOut.String()), "\n")
	if len(repLines) != 9 {
		t.Fatalf("expected 9 replay responses, got %d:\n%s", len(repLines), repOut.String())
	}
	if !strings.Contains(repLines[2], `"data":"aW5pdA=="`) {
		t.Fatalf("expected fs.read to return recorded input 'init' (aW5pdA==), got %s", repLines[2])
	}
	if err := rr.CheckComplete(); err != nil {
		t.Fatalf("CheckComplete: %v", err)
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMaterialiseConfinement(t *testing.T) {
	newRecHandler := func(root string) (*harness.RecordHandler, *trace.RunRecorder) {
		store := vfs.NewMemStore()
		rec := trace.Record(store)
		if err := rec.World().WriteFile("hello.txt", []byte("world"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := harness.NewRecordHandler(rec)
		if root != "" {
			h.SetMaterialiseRoot(root)
		}
		return h, rec
	}

	t.Run("missing_root_fails_closed", func(t *testing.T) {
		h, _ := newRecHandler("")
		target := t.TempDir()
		frames := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
			`{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":` + mustJSONString(t, target) + `}}`,
		}, "\n") + "\n"
		var out bytes.Buffer
		if err := harness.NewServer(strings.NewReader(frames), &out, h).Serve(); err == nil {
			t.Fatalf("expected materialise without SetMaterialiseRoot to fail closed, output=%s", out.String())
		}
	})

	t.Run("in_root_relative_and_absolute_succeed", func(t *testing.T) {
		root := t.TempDir()
		h, _ := newRecHandler(root)
		absSub := filepath.Join(root, "abs-out")
		frames := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
			`{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":"rel-out"}}`,
			`{"jsonrpc":"2.0","id":3,"method":"materialise","params":{"dir":` + mustJSONString(t, absSub) + `}}`,
			`{"jsonrpc":"2.0","id":4,"method":"done","params":{}}`,
		}, "\n") + "\n"
		var out bytes.Buffer
		if err := harness.NewServer(strings.NewReader(frames), &out, h).Serve(); err != nil {
			t.Fatalf("in-root materialise failed: %v", err)
		}
		for _, p := range []string{filepath.Join(root, "rel-out", "hello.txt"), filepath.Join(absSub, "hello.txt")} {
			b, err := os.ReadFile(p) //nolint:gosec // test verifies in-root materialized file
			if err != nil || string(b) != "world" {
				t.Fatalf("read %s = (%q, %v), want (world, nil)", p, b, err)
			}
		}
	})

	t.Run("out_of_root_and_traversal_rejected", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		for name, dir := range map[string]string{
			"absolute_outside": outside,
			"relative_parent":  "../escape",
			"nested_traversal": "sub/../../escape",
		} {
			t.Run(name, func(t *testing.T) {
				h, _ := newRecHandler(root)
				frames := strings.Join([]string{
					`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
					`{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":` + mustJSONString(t, dir) + `}}`,
				}, "\n") + "\n"
				var out bytes.Buffer
				if err := harness.NewServer(strings.NewReader(frames), &out, h).Serve(); err == nil {
					t.Fatalf("expected %s (%q) to fail closed", name, dir)
				}
			})
		}
	})

	t.Run("symlink_escape_rejected", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		link := filepath.Join(root, "link-out")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("symlink creation unsupported: %v", err)
		}
		for name, dir := range map[string]string{
			"direct_symlink": link,
			"child_of_link":  filepath.Join(link, "nested"),
		} {
			t.Run(name, func(t *testing.T) {
				h, _ := newRecHandler(root)
				frames := strings.Join([]string{
					`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
					`{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":` + mustJSONString(t, dir) + `}}`,
				}, "\n") + "\n"
				var out bytes.Buffer
				if err := harness.NewServer(strings.NewReader(frames), &out, h).Serve(); err == nil {
					t.Fatalf("expected symlink escape %s to fail closed", name)
				}
				if _, err := os.Stat(filepath.Join(outside, "hello.txt")); err == nil {
					t.Fatalf("file was written outside root via symlink!")
				}
			})
		}
	})
}

func TestContinueHandlerExtendedAndConfinement(t *testing.T) {
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if err := rec.World().WriteFile("seed.txt", []byte("seeded"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("plan")
	if err := rec.World().WriteFile("out.txt", []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.Step("act")
	origBundle := &trace.Bundle{Recording: rec.Recording(), Store: store}

	t.Run("fs_input_and_in_root_materialise", func(t *testing.T) {
		cont, err := trace.ContinueFromStep(store, origBundle, 1, "orig.zip")
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		matDir := filepath.Join(root, "out")
		h := harness.NewContinueHandler(cont)
		h.SetMaterialiseRoot(root)

		frames := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
			`{"jsonrpc":"2.0","id":2,"method":"fs.write","params":{"path":"seed.txt","data":"c2VlZGVk","mode":420}}`,
			`{"jsonrpc":"2.0","id":3,"method":"step","params":{"name":"plan"}}`,
			`{"jsonrpc":"2.0","id":4,"method":"fs.read","params":{"path":"seed.txt"}}`,
			`{"jsonrpc":"2.0","id":5,"method":"fs.list","params":{"path":"."}}`,
			`{"jsonrpc":"2.0","id":6,"method":"input","params":{"name":"live_input","files":{"in.txt":"aW4="}}}`,
			`{"jsonrpc":"2.0","id":7,"method":"fs.write","params":{"path":"out.txt","data":"bmV3","mode":420}}`,
			`{"jsonrpc":"2.0","id":8,"method":"materialise","params":{"dir":` + mustJSONString(t, matDir) + `}}`,
			`{"jsonrpc":"2.0","id":9,"method":"step","params":{"name":"act_live"}}`,
			`{"jsonrpc":"2.0","id":10,"method":"done","params":{}}`,
		}, "\n") + "\n"

		var out bytes.Buffer
		srv := harness.NewServer(strings.NewReader(frames), &out, h)
		srv.SetRequireHandshake(true)
		if err := srv.Serve(); err != nil {
			t.Fatalf("Serve failed: %v\nout=%s", err, out.String())
		}
		if !strings.Contains(out.String(), `"data":"c2VlZGVk"`) {
			t.Fatalf("expected fs.read to return seeded data, got: %s", out.String())
		}
		if !strings.Contains(out.String(), `"name":"seed.txt"`) {
			t.Fatalf("expected fs.list to include seed.txt, got: %s", out.String())
		}
		got, err := os.ReadFile(filepath.Join(matDir, "out.txt")) //nolint:gosec
		if err != nil || string(got) != "new" {
			t.Fatalf("materialised out.txt = (%q, %v), want %q", string(got), err, "new")
		}
		gotIn, err := os.ReadFile(filepath.Join(matDir, "in.txt")) //nolint:gosec
		if err != nil || string(gotIn) != "in" {
			t.Fatalf("materialised in.txt = (%q, %v), want %q", string(gotIn), err, "in")
		}
	})

	t.Run("materialise_unset_root_and_escape_fail_closed", func(t *testing.T) {
		for name, configure := range map[string]func(*harness.ContinueHandler) string{
			"unset_root": func(_ *harness.ContinueHandler) string {
				return t.TempDir()
			},
			"traversal": func(h *harness.ContinueHandler) string {
				h.SetMaterialiseRoot(t.TempDir())
				return "../escape"
			},
		} {
			t.Run(name, func(t *testing.T) {
				cont, err := trace.ContinueFromStep(store, origBundle, 1, "orig.zip")
				if err != nil {
					t.Fatal(err)
				}
				h := harness.NewContinueHandler(cont)
				dir := configure(h)
				frames := strings.Join([]string{
					`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`,
					`{"jsonrpc":"2.0","id":2,"method":"materialise","params":{"dir":` + mustJSONString(t, dir) + `}}`,
				}, "\n") + "\n"
				var out bytes.Buffer
				srv := harness.NewServer(strings.NewReader(frames), &out, h)
				srv.SetRequireHandshake(true)
				if err := srv.Serve(); err == nil {
					t.Fatalf("expected %s to fail closed", name)
				}
			})
		}
	})
}
