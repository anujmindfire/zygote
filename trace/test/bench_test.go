package trace_test

import (
	"fmt"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func BenchmarkRecordingOverhead(b *testing.B) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")
	effectVal := []byte("model completion payload for realistic step overhead benchmark")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Recorder().Record("model", "prompt", func() ([]byte, error) { return effectVal, nil }); err != nil {
			b.Fatal(err)
		}
		if err := r.World().WriteFile(fmt.Sprintf("src/file_%d.go", i%64), effectVal, 0o644); err != nil {
			b.Fatal(err)
		}
		r.Step("step")
	}
}

func BenchmarkReplayThroughput(b *testing.B) {
	const numSteps = 200
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")
	effectVal := []byte("model completion payload for realistic replay throughput benchmark")
	for i := 0; i < numSteps; i++ {
		if _, err := r.Recorder().Record("model", fmt.Sprintf("k%d", i), func() ([]byte, error) { return effectVal, nil }); err != nil {
			b.Fatal(err)
		}
		if err := r.World().WriteFile(fmt.Sprintf("src/file_%d.go", i%32), effectVal, 0o644); err != nil {
			b.Fatal(err)
		}
		r.Step("step")
	}

	bundle := &trace.Bundle{
		Recording: r.Recording(),
		Store:     store,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		replayer, err := trace.Replay(store, bundle)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()

		for j := 0; j < numSteps; j++ {
			val, err := replayer.ReplayEffect("model", fmt.Sprintf("k%d", j))
			if err != nil {
				b.Fatal(err)
			}
			if err := replayer.World().WriteFile(fmt.Sprintf("src/file_%d.go", j%32), val, 0o644); err != nil {
				b.Fatal(err)
			}
			chk, err := replayer.Step("step")
			if err != nil || !chk.Match {
				b.Fatalf("replay step mismatch at %d: %v", j, err)
			}
		}
		if err := replayer.CheckComplete(); err != nil {
			b.Fatalf("CheckComplete failed: %v", err)
		}
	}
}
