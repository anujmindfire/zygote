package harness_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindfire-test/zygote/harness"
	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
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
	srv := harness.NewServer(strings.NewReader(recordFrames), &recOut, harness.NewRecordHandler(rec))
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
	repSrv := harness.NewServer(strings.NewReader(replayFrames), &repOut, harness.NewReplayHandler(rr))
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
