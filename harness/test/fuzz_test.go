package harness_test

import (
	"bytes"
	"testing"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

// FuzzServerFrames ensures the stdio JSON-RPC server never panics on arbitrary input frames (SRS §11.1).
func FuzzServerFrames(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}` + "\n"))
	f.Add([]byte(`{"jsonrpc":"2.0","id":2,"method":"done","params":{}}` + "\n"))
	f.Add([]byte(`not json at all` + "\n"))
	f.Add([]byte(`{"jsonrpc":"2.0","id":3,"method":"fs.write","params":{"path":"../escape","data":"aGk="}}` + "\n"))

	f.Fuzz(func(_ *testing.T, data []byte) {
		store := vfs.NewMemStore()
		rec := trace.Record(store)
		var out bytes.Buffer
		srv := harness.NewServer(bytes.NewReader(data), &out, harness.NewRecordHandler(rec))
		_ = srv.Serve()
	})
}
