package vfs_test

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/mindfiredigital/zygote/vfs"
)

func reportP99Micros(b *testing.B, samples []time.Duration) {
	b.Helper()
	if len(samples) == 0 {
		return
	}
	slices.Sort(samples)
	idx := int(float64(len(samples)-1) * 0.99)
	b.ReportMetric(float64(samples[idx].Nanoseconds())/1000.0, "p99-µs/op")
}

func BenchmarkForkLargeWorld(b *testing.B) {
	s := vfs.NewMemStore()
	w := vfs.NewWorld(s)

	for i := 0; i < 10000; i++ {
		path := fmt.Sprintf("dir/file_%d.txt", i)
		if err := w.WriteFile(path, []byte("data"), 0o644); err != nil {
			b.Fatalf("WriteFile failed: %v", err)
		}
	}

	snap := w.Snapshot()
	// Sample 1000 fork latencies for p99 without perturbing ns/op in the tight loop.
	samples := make([]time.Duration, 1000)
	for i := range samples {
		t0 := time.Now()
		_ = vfs.Fork(s, snap)
		samples[i] = time.Since(t0)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = vfs.Fork(s, snap)
	}
	b.StopTimer()
	reportP99Micros(b, samples)
}

// BenchmarkSnapshotLargeWorld measures NFR-1.2: Snapshot is O(1), p99 < 1 µs.
func BenchmarkSnapshotLargeWorld(b *testing.B) {
	s := vfs.NewMemStore()
	w := vfs.NewWorld(s)

	for i := 0; i < 10000; i++ {
		path := fmt.Sprintf("dir/file_%d.txt", i)
		if err := w.WriteFile(path, []byte("data"), 0o644); err != nil {
			b.Fatalf("WriteFile failed: %v", err)
		}
	}

	samples := make([]time.Duration, 1000)
	for i := range samples {
		t0 := time.Now()
		_ = w.Snapshot()
		samples[i] = time.Since(t0)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = w.Snapshot()
	}
	b.StopTimer()
	reportP99Micros(b, samples)
}

// BenchmarkWriteFileLargeWorld measures NFR-1.3: writing one file with unique content into a 100,000-file world (O(depth)).
func BenchmarkWriteFileLargeWorld(b *testing.B) {
	s := vfs.NewMemStore()
	w := vfs.NewWorld(s)

	const numFiles = 100_000
	blobHash, err := s.Put([]byte("x"))
	if err != nil {
		b.Fatalf("Put setup failed: %v", err)
	}
	{
		specs := make([]vfs.FileSpec, numFiles)
		for i := 0; i < numFiles; i++ {
			specs[i] = vfs.FileSpec{
				Path: fmt.Sprintf("d%02d/s%02d/file_%06d.txt", i%100, (i/100)%100, i),
				Hash: blobHash,
				Size: 1,
				Mode: 0o644,
			}
		}
		if err := w.ApplyBatch(specs); err != nil {
			b.Fatalf("ApplyBatch setup failed: %v", err)
		}
	}
	runtime.GC()
	baseSnap := w.Snapshot()
	payload := make([]byte, 32)
	var iter uint64
	samples := make([]time.Duration, 0, 4096)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		iter++
		binary.BigEndian.PutUint64(payload[:8], iter)
		fw := vfs.Fork(s, baseSnap)
		t0 := time.Now()
		if err := fw.WriteFile("d00/s00/file_000000.txt", payload, 0o644); err != nil {
			b.Fatalf("WriteFile failed: %v", err)
		}
		samples = append(samples, time.Since(t0))
	}
	b.StopTimer()
	reportP99Micros(b, samples)
}

// BenchmarkDiffLargeWorld measures NFR-1.4: diffing two 10,000-file worlds differing in k=5 files (O(k*depth)).
func BenchmarkDiffLargeWorld(b *testing.B) {
	s := vfs.NewMemStore()
	w := vfs.NewWorld(s)

	for i := 0; i < 10_000; i++ {
		p := fmt.Sprintf("d%02d/file_%05d.txt", i%50, i)
		if err := w.WriteFile(p, []byte("same"), 0o644); err != nil {
			b.Fatalf("WriteFile setup failed: %v", err)
		}
	}
	snapA := w.Snapshot()
	for i := 0; i < 5; i++ {
		p := fmt.Sprintf("d%02d/file_%05d.txt", i, i)
		if err := w.WriteFile(p, []byte("changed"), 0o644); err != nil {
			b.Fatalf("WriteFile mutate failed: %v", err)
		}
	}
	snapB := w.Snapshot()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		changes, err := vfs.Diff(s, snapA, snapB)
		if err != nil || len(changes) != 5 {
			b.Fatalf("Diff = (%d, %v), want (5, nil)", len(changes), err)
		}
	}
}

var sampleWorkload = []byte(`
package main

import (
	"context"
	"fmt"
	"os"
)

type Config struct {
	Name    string
	Version int
	Tags    []string
}

func Process(ctx context.Context, cfg Config) error {
	if cfg.Name == "" {
		return fmt.Errorf("name is required")
	}
	for i, tag := range cfg.Tags {
		fmt.Printf("tag[%d] = %s\n", i, tag)
	}
	return nil
}
`)

func BenchmarkDiskStore_Put_Raw(b *testing.B) {
	tmpDir := b.TempDir()
	store, _ := vfs.NewDiskStore(tmpDir)

	b.SetBytes(int64(len(sampleWorkload)))
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		data := append([]byte(fmt.Sprintf("// run %d\n", i)), sampleWorkload...)
		_, _ = store.Put(data)
	}
}

func BenchmarkDiskStore_Put_Zstd(b *testing.B) {
	tmpDir := b.TempDir()
	store, _ := vfs.NewCompressedDiskStore(tmpDir)

	b.SetBytes(int64(len(sampleWorkload)))
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		data := append([]byte(fmt.Sprintf("// run %d\n", i)), sampleWorkload...)
		_, _ = store.Put(data)
	}
}

func BenchmarkDiskStore_Get_Raw(b *testing.B) {
	tmpDir := b.TempDir()
	store, _ := vfs.NewDiskStore(tmpDir)
	h, _ := store.Put(sampleWorkload)

	b.SetBytes(int64(len(sampleWorkload)))
	b.ResetTimer()
	for b.Loop() {
		_, _ = store.Get(h)
	}
}

func BenchmarkDiskStore_Get_Zstd(b *testing.B) {
	tmpDir := b.TempDir()
	store, _ := vfs.NewCompressedDiskStore(tmpDir)
	h, _ := store.Put(sampleWorkload)

	b.SetBytes(int64(len(sampleWorkload)))
	b.ResetTimer()
	for b.Loop() {
		_, _ = store.Get(h)
	}
}
