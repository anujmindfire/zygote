// Package vfs provides content-addressed virtual filesystem primitives.
package vfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
)

const (
	// DefaultCDCMin is the minimum content-defined chunk size (16 KiB).
	DefaultCDCMin = 16 << 10
	// DefaultCDCAvg is the target average content-defined chunk size (64 KiB).
	DefaultCDCAvg = 64 << 10
	// DefaultCDCMax is the maximum content-defined chunk size (256 KiB).
	DefaultCDCMax = 256 << 10
	// DefaultCDCThreshold is the minimum file size to apply content-defined chunking (256 KiB).
	DefaultCDCThreshold = 256 << 10
)

var (
	cdcMagic = []byte{'Z', 'Y', 'G', 'C', 0x01}

	// ErrInvalidChunkManifest is returned when a chunk manifest blob is malformed.
	ErrInvalidChunkManifest = errors.New("invalid CDC chunk manifest")
)

// CDCConfig configures content-defined chunking (SRS FR-1.12).
type CDCConfig struct {
	MinSize   int
	AvgSize   int
	MaxSize   int
	Threshold int
}

// DefaultCDCConfig returns the default FastCDC parameters (16 KiB min, 64 KiB avg, 256 KiB max/threshold).
func DefaultCDCConfig() CDCConfig {
	return CDCConfig{
		MinSize:   DefaultCDCMin,
		AvgSize:   DefaultCDCAvg,
		MaxSize:   DefaultCDCMax,
		Threshold: DefaultCDCThreshold,
	}
}

func normalizeCDCConfig(cfg CDCConfig) CDCConfig {
	if cfg.MinSize <= 0 {
		cfg.MinSize = DefaultCDCMin
	}
	if cfg.AvgSize <= 0 {
		cfg.AvgSize = DefaultCDCAvg
	}
	if cfg.MaxSize <= 0 {
		cfg.MaxSize = DefaultCDCMax
	}
	if cfg.Threshold <= 0 {
		cfg.Threshold = DefaultCDCThreshold
	}
	if cfg.MinSize > cfg.AvgSize {
		cfg.MinSize = cfg.AvgSize
	}
	if cfg.MaxSize < cfg.AvgSize {
		cfg.MaxSize = cfg.AvgSize
	}
	return cfg
}

// gearTable is a deterministic 256-entry table generated via SplitMix64 for Gear rolling hashing.
var gearTable = func() [256]uint64 {
	var t [256]uint64
	state := uint64(0x9e3779b97f4a7c15)
	for i := range t {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		t[i] = z ^ (z >> 31)
	}
	return t
}()

// ChunkData splits data into content-defined chunks using Gear-hash FastCDC (FR-1.12).
func ChunkData(data []byte, cfg CDCConfig) [][]byte {
	cfg = normalizeCDCConfig(cfg)
	if len(data) == 0 {
		return nil
	}
	if len(data) <= cfg.MinSize {
		return [][]byte{data}
	}

	avgBits := bits.Len(uint(cfg.AvgSize)) - 1 //nolint:gosec // normalizeCDCConfig guarantees AvgSize > 0
	if avgBits < 1 {
		avgBits = 1
	}
	// FastCDC uses a tighter mask before avgSize and a looser mask after avgSize.
	maskS := (uint64(1) << (avgBits + 1)) - 1
	maskL := (uint64(1) << (avgBits - 1)) - 1
	if maskL == 0 {
		maskL = 1
	}

	var chunks [][]byte
	for offset := 0; offset < len(data); {
		rem := len(data) - offset
		if rem <= cfg.MinSize {
			chunks = append(chunks, data[offset:])
			break
		}
		maxLen := cfg.MaxSize
		if rem < maxLen {
			maxLen = rem
		}
		normalSize := cfg.AvgSize
		if normalSize > maxLen {
			normalSize = maxLen
		}

		var fp uint64
		i := cfg.MinSize
		cut := maxLen

		for ; i < normalSize; i++ {
			fp = (fp << 1) + gearTable[data[offset+i]]
			if (fp & maskS) == 0 {
				cut = i + 1
				break
			}
		}
		if cut == maxLen {
			for ; i < maxLen; i++ {
				fp = (fp << 1) + gearTable[data[offset+i]]
				if (fp & maskL) == 0 {
					cut = i + 1
					break
				}
			}
		}

		chunks = append(chunks, data[offset:offset+cut])
		offset += cut
	}
	return chunks
}

// EncodeChunkManifest serializes an ordered list of chunk hashes into a canonical manifest blob.
func EncodeChunkManifest(hashes []Hash) []byte {
	buf := make([]byte, len(cdcMagic)+4+len(hashes)*32)
	copy(buf, cdcMagic)
	binary.BigEndian.PutUint32(buf[len(cdcMagic):len(cdcMagic)+4], uint32(len(hashes))) //nolint:gosec // chunk count fits uint32
	pos := len(cdcMagic) + 4
	for _, h := range hashes {
		copy(buf[pos:pos+32], h[:])
		pos += 32
	}
	return buf
}

// MaxChunkedFileSize bounds the maximum reassembled size returned by ReadChunked
// to prevent OOM amplification from hostile manifests repeating chunk hashes.
const MaxChunkedFileSize = 256 << 20 // 256 MiB

// DecodeChunkManifest checks if b is a valid CDC chunk manifest and returns its chunk hashes.
func DecodeChunkManifest(b []byte) ([]Hash, bool) {
	headerLen := len(cdcMagic) + 4
	if len(b) < headerLen || !bytes.Equal(b[:len(cdcMagic)], cdcMagic) {
		return nil, false
	}
	count := binary.BigEndian.Uint32(b[len(cdcMagic):headerLen])
	bodyLen := len(b) - headerLen
	if bodyLen < 0 || bodyLen%32 != 0 || bodyLen/32 != int(count) {
		return nil, false
	}
	hashes := make([]Hash, int(count))
	pos := headerLen
	for i := 0; i < int(count); i++ {
		copy(hashes[i][:], b[pos:pos+32])
		pos += 32
	}
	return hashes, true
}

// StoreChunked splits data using CDC, stores each chunk in store, and stores the
// chunk manifest blob. It returns the manifest hash and the list of chunk hashes.
func StoreChunked(store Store, data []byte, cfg CDCConfig) (Hash, []Hash, error) {
	chunks := ChunkData(data, cfg)
	hashes := make([]Hash, len(chunks))
	for i, c := range chunks {
		h, err := store.Put(c)
		if err != nil {
			return Hash{}, nil, fmt.Errorf("storing chunk %d: %w", i, err)
		}
		hashes[i] = h
	}
	manifest := EncodeChunkManifest(hashes)
	manifestHash, err := store.Put(manifest)
	if err != nil {
		return Hash{}, nil, fmt.Errorf("storing chunk manifest: %w", err)
	}
	return manifestHash, hashes, nil
}

// ReadChunked reads a blob from store, transparently reassembling chunks if it is a CDC manifest.
func ReadChunked(store Store, h Hash) ([]byte, error) {
	b, ok := store.Get(h)
	if !ok {
		return nil, ErrNotFound
	}
	hashes, isManifest := DecodeChunkManifest(b)
	if !isManifest {
		return b, nil
	}
	var out bytes.Buffer
	for _, ch := range hashes {
		chunk, ok := store.Get(ch)
		if !ok {
			return nil, ErrMissingBlock
		}
		if out.Len()+len(chunk) > MaxChunkedFileSize {
			return nil, ErrInvalidChunkManifest
		}
		out.Write(chunk)
	}
	return out.Bytes(), nil
}
