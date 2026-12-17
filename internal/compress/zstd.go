// Package compress provides high-performance Zstandard (zstd) compression utilities.
package compress

import (
	"bytes"

	"github.com/klauspost/compress/zstd"
)

// MaxDecompressedSize bounds the maximum decoded payload size of a single zstd object (64 MiB).
const MaxDecompressedSize = 64 << 20

// ZstdMagic is the 4-byte magic header identifying a standard Zstandard frame (0xFD2FB528 little-endian).
var ZstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// IsCompressed checks if the data begins with the Zstandard magic header.
func IsCompressed(data []byte) bool {
	return len(data) >= 4 && bytes.Equal(data[:4], ZstdMagic)
}

// Both EncodeAll and DecodeAll on klauspost/compress/zstd are safe for concurrent use,
// so sharing one encoder and one decoder avoids pooling unclosed background decoder goroutines.
var (
	sharedEncoder = func() *zstd.Encoder {
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
		if err != nil {
			panic(err)
		}
		return enc
	}()
	sharedDecoder = func() *zstd.Decoder {
		dec, err := zstd.NewReader(
			nil,
			zstd.WithDecoderMaxMemory(MaxDecompressedSize),
			zstd.WithDecoderMaxWindow(MaxDecompressedSize),
		)
		if err != nil {
			panic(err)
		}
		return dec
	}()
)

// Compress compresses src using Zstandard.
func Compress(src []byte) []byte {
	return sharedEncoder.EncodeAll(src, make([]byte, 0, len(src)))
}

// Decompress decompresses a Zstandard-compressed payload up to MaxDecompressedSize bytes.
func Decompress(src []byte) ([]byte, error) {
	return sharedDecoder.DecodeAll(src, nil)
}
