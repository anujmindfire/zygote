package trace_test

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func benchmarkBundleExport(b *testing.B, compress bool, filename string) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "bench")
	r.Step("init")

	baseContent := bytes.Repeat([]byte("package main\n\nfunc Process() {\n\t// representative codebase workload\n}\n"), 200)
	for i := 0; i < 50; i++ {
		content := append([]byte(fmt.Sprintf("// file %d\n", i)), baseContent...)
		if err := r.World().WriteFile(fmt.Sprintf("pkg/file_%02d.go", i), content, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	r.Step("files")
	rec := r.Recording()

	tmpDir := b.TempDir()
	out := filepath.Join(tmpDir, filename)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := trace.ExportBundle(out, store, rec, trace.ExportOptions{Compress: compress}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBundle_Export_Deflate(b *testing.B) {
	benchmarkBundleExport(b, false, "deflate.zip")
}

func BenchmarkBundle_Export_Zstd(b *testing.B) {
	benchmarkBundleExport(b, true, "zstd.zip")
}

func BenchmarkBundle_Import_Deflate(b *testing.B) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "bench")
	r.Step("init")

	largeContent := bytes.Repeat([]byte("package main\n\nfunc Process() {\n\t// representative codebase workload\n}\n"), 200)
	_ = r.World().WriteFile("main.go", largeContent, 0644)
	r.Step("files")
	rec := r.Recording()

	tmpDir := b.TempDir()
	bundlePath := filepath.Join(tmpDir, "deflate.zip")
	_ = trace.ExportBundle(bundlePath, store, rec, trace.ExportOptions{Compress: false})

	b.ResetTimer()
	for b.Loop() {
		dstStore := vfs.NewMemStore()
		_, _ = trace.ImportFile(bundlePath, dstStore)
	}
}

func BenchmarkBundle_Import_Zstd(b *testing.B) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("agent", "bench")
	r.Step("init")

	largeContent := bytes.Repeat([]byte("package main\n\nfunc Process() {\n\t// representative codebase workload\n}\n"), 200)
	_ = r.World().WriteFile("main.go", largeContent, 0644)
	r.Step("files")
	rec := r.Recording()

	tmpDir := b.TempDir()
	bundlePath := filepath.Join(tmpDir, "zstd.zip")
	_ = trace.ExportBundle(bundlePath, store, rec, trace.ExportOptions{Compress: true})

	b.ResetTimer()
	for b.Loop() {
		dstStore := vfs.NewMemStore()
		_, _ = trace.ImportFile(bundlePath, dstStore)
	}
}
