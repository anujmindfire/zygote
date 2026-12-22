package harness_test

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func BenchmarkHarnessRoundTrip(b *testing.B) {
	// NFR-1.8 Harness round trip (synchronous effect call): p99 < 1 ms.
	srvInR, clientOutW := io.Pipe()
	clientInR, srvOutW := io.Pipe()

	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")

	srv := harness.NewServer(srvInR, srvOutW, harness.NewRecordHandler(rec))
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve()
	}()

	reader := bufio.NewReader(clientInR)
	// Perform handshake outside timed loop.
	if _, err := io.WriteString(clientOutW, `{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"version":1}}`+"\n"); err != nil {
		b.Fatal(err)
	}
	if _, err := reader.ReadBytes('\n'); err != nil {
		b.Fatal(err)
	}

	latencies := make([]time.Duration, 0, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"effect","params":{"op":"model","key":"k","value":"b2s="}}`+"\n", i+2)
		if _, err := io.WriteString(clientOutW, req); err != nil {
			b.Fatal(err)
		}
		if _, err := reader.ReadBytes('\n'); err != nil {
			b.Fatal(err)
		}
		latencies = append(latencies, time.Since(t0))
	}
	b.StopTimer()

	_ = clientOutW.Close()
	if err := <-done; err != nil {
		b.Fatalf("Serve error: %v", err)
	}
	_ = clientInR.Close()
	_ = srvOutW.Close()

	if len(latencies) > 0 {
		slices.Sort(latencies)
		p99Idx := int(float64(len(latencies)-1) * 0.99)
		p99Us := float64(latencies[p99Idx].Nanoseconds()) / 1000.0
		b.ReportMetric(p99Us, "p99-µs/op")
	}
}
