package trace

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"testing"

	"github.com/mindfire-test/zygote/vfs"
)

// FuzzImportZip ensures the bundle zip reader never panics on arbitrary or hostile bytes (SRS §11.1).
func FuzzImportZip(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("PK\x03\x04corrupt"))

	// Seed with a valid minimal bundle zip.
	var valid bytes.Buffer
	store := vfs.NewMemStore()
	rec := Record(store)
	rec.Step("init")
	if err := writeZip(&valid, store, rec.Recording(), nil, nil, false); err == nil {
		f.Add(valid.Bytes())
	}

	f.Fuzz(func(_ *testing.T, data []byte) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		_, _ = importZip(zr, vfs.NewMemStore(), nil)
	})
}

// FuzzRecordingJSON ensures unmarshalling arbitrary JSON into Recording never panics (SRS §11.1).
func FuzzRecordingJSON(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"version":1,"steps":[{"n":0,"name":"init","root":""}],"effects":[]}`))

	f.Fuzz(func(_ *testing.T, data []byte) {
		var rec Recording
		_ = json.Unmarshal(data, &rec)
	})
}
