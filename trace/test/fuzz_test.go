package trace_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

// FuzzImportZip ensures the bundle zip reader never panics on arbitrary or hostile bytes (SRS §11.1).
func FuzzImportZip(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("PK\x03\x04corrupt"))

	// Seed with a valid minimal bundle zip.
	seedPath := filepath.Join(f.TempDir(), "seed.zip")
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	if err := trace.ExportFile(seedPath, store, rec.Recording()); err == nil {
		if raw, rerr := os.ReadFile(seedPath); rerr == nil { //nolint:gosec // fuzz seed written inside f.TempDir()
			f.Add(raw)
		}
	}

	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _ = trace.ImportBytes(data, vfs.NewMemStore())
	})
}

// FuzzRecordingJSON ensures unmarshalling arbitrary JSON into Recording never panics (SRS §11.1).
func FuzzRecordingJSON(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"version":1,"steps":[{"n":0,"name":"init","root":""}],"effects":[]}`))

	f.Fuzz(func(_ *testing.T, data []byte) {
		var rec trace.Recording
		_ = json.Unmarshal(data, &rec)
	})
}
