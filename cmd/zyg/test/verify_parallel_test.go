package cli_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestReplayCorpusParallelBoundedWorkersAndDeterministicOrder(t *testing.T) {
	requireShell(t)
	const total = 12
	corpus := t.TempDir()

	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if _, err := rec.Recorder().Record("model", "k1", func() ([]byte, error) { return []byte("ok"), nil }); err != nil {
		t.Fatal(err)
	}
	rec.Step("done")
	recording := rec.Recording()

	wantNames := make([]string, total)
	for i := range total {
		name := fmt.Sprintf("rec-%02d.zip", i)
		wantNames[i] = name
		if err := trace.ExportFile(filepath.Join(corpus, name), store, recording); err != nil {
			t.Fatal(err)
		}
	}

	agent := fakeAgent(t, "effect|model|k1|"+b64Ok, "step|done")
	res := runZygSplit(t, nil, "verify", "--corpus", corpus, "--workers", "3", "--agent", agent, "--json")
	if res.code != 0 {
		t.Fatalf("verify --workers 3 exit=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
	}

	var report struct {
		Recordings []struct {
			Bundle  string `json:"bundle"`
			Verdict string `json:"verdict"`
		} `json:"recordings"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &report); err != nil {
		t.Fatalf("unmarshal verify json: %v (stdout=%q)", err, res.stdout)
	}
	if len(report.Recordings) != total {
		t.Fatalf("got %d recordings, want %d", len(report.Recordings), total)
	}
	for i, r := range report.Recordings {
		if r.Bundle != wantNames[i] {
			t.Fatalf("result[%d].Bundle = %q, want %q (ordering must be deterministic)", i, r.Bundle, wantNames[i])
		}
		if r.Verdict != "match" {
			t.Fatalf("result[%d].Verdict = %q, want match", i, r.Verdict)
		}
	}
}
