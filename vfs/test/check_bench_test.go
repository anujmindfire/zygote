package vfs_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const validBenchOutput = `
BenchmarkForkLargeWorld-8        	10000000	         2.2 ns/op	         0.04 p99-µs/op	       0 B/op	       0 allocs/op
BenchmarkSnapshotLargeWorld-8    	10000000	         2.5 ns/op	         0.05 p99-µs/op	       0 B/op	       0 allocs/op
BenchmarkWriteFileLargeWorld-8   	    1000	     45000 ns/op	        65.0 p99-µs/op	   88416 B/op	     239 allocs/op
BenchmarkDiffLargeWorld-8        	     400	    160000 ns/op	  306088 B/op	    2144 allocs/op
BenchmarkRecordingOverhead-8     	    2000	     30000 ns/op	   35000 B/op	      85 allocs/op
BenchmarkReplayThroughput-8      	      24	   2700000 ns/op	 2047413 B/op	    9996 allocs/op
BenchmarkHarnessRoundTrip-8      	    5000	     12000 ns/op	        25.0 p99-µs/op	    2200 B/op	      33 allocs/op
BenchmarkImportBundle100k-8      	       3	 600000000 ns/op	383000000 B/op	 2134498 allocs/op
`

func TestCheckBenchScriptEnforcesSRSP99Thresholds(t *testing.T) {
	script := filepath.Join("..", "..", "scripts", "check_bench.sh")

	runGate := func(input string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "bash", script) //nolint:gosec // invokes checked-in benchmark gate script
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	t.Run("valid_output_passes", func(t *testing.T) {
		out, err := runGate(validBenchOutput)
		if err != nil {
			t.Fatalf("expected valid benchmark output to pass, got err=%v\n%s", err, out)
		}
	})

	cases := []struct {
		name    string
		mutate  func(string) string
		wantErr string
	}{
		{
			name: "writefile_mean_60us_p99_118.9us_must_fail",
			mutate: func(s string) string {
				return strings.Replace(s,
					"45000 ns/op\t        65.0 p99-µs/op",
					"60000 ns/op\t       118.9 p99-µs/op", 1)
			},
			wantErr: "BenchmarkWriteFileLargeWorld",
		},
		{
			name: "writefile_exact_boundary_100us_must_fail",
			mutate: func(s string) string {
				return strings.Replace(s, "65.0 p99-µs/op", "100.0 p99-µs/op", 1)
			},
			wantErr: "BenchmarkWriteFileLargeWorld",
		},
		{
			name: "fork_mean_ok_p99_fail",
			mutate: func(s string) string {
				return strings.Replace(s, "0.04 p99-µs/op", "1.20 p99-µs/op", 1)
			},
			wantErr: "BenchmarkForkLargeWorld",
		},
		{
			name: "missing_p99_metric_must_fail",
			mutate: func(s string) string {
				return strings.Replace(s, "\t         0.05 p99-µs/op", "", 1)
			},
			wantErr: "MISSING metric p99-µs/op",
		},
		{
			name: "missing_benchmark_must_fail",
			mutate: func(s string) string {
				return strings.Replace(s, "BenchmarkImportBundle100k-8", "BenchmarkOther-8", 1)
			},
			wantErr: "MISSING benchmark BenchmarkImportBundle100k",
		},
		{
			name: "malformed_metric_must_fail",
			mutate: func(s string) string {
				return strings.Replace(s, "65.0 p99-µs/op", "NaN p99-µs/op", 1)
			},
			wantErr: "MALFORMED metric",
		},
		{
			name: "failed_benchmark_command_must_fail",
			mutate: func(s string) string {
				return s + "\nFAIL\tgithub.com/mindfiredigital/zygote/vfs/test\t0.1s\n"
			},
			wantErr: "BENCHMARK COMMAND FAILED",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runGate(tc.mutate(validBenchOutput))
			if err == nil {
				t.Fatalf("expected %s to fail gate, but passed:\n%s", tc.name, out)
			}
			if !strings.Contains(out, tc.wantErr) {
				t.Fatalf("expected output to mention %q, got:\n%s", tc.wantErr, out)
			}
		})
	}
}
