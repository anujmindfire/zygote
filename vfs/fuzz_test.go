package vfs

import (
	"bytes"
	"testing"
)

// FuzzDecodeTree ensures DecodeTree never panics on arbitrary bytes and that any
// successfully decoded tree round-trips cleanly through Encode/DecodeTree (SRS §11.1).
func FuzzDecodeTree(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 0})
	t := Tree{
		{Name: "a.txt", Kind: KindFile, Mode: 0o644, Size: 5},
		{Name: "dir", Kind: KindDir, Mode: 0o755, Size: 0},
	}
	f.Add(t.Encode())

	f.Fuzz(func(t *testing.T, data []byte) {
		decoded, err := DecodeTree(data)
		if err != nil {
			return
		}
		reencoded := decoded.Encode()
		decoded2, err := DecodeTree(reencoded)
		if err != nil {
			t.Fatalf("re-encoded tree failed to decode: %v", err)
		}
		if !bytes.Equal(reencoded, decoded2.Encode()) {
			t.Fatalf("tree encoding not canonical on second round-trip")
		}
	})
}
