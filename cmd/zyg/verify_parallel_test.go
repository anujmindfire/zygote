package main

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestReplayCorpusParallelBoundedWorkersAndDeterministicOrder(t *testing.T) {
	const total = 12
	const maxWorkers = 3

	names := make([]string, total)
	for i := range names {
		names[i] = fmt.Sprintf("rec-%02d.zip", i)
	}

	var active atomic.Int32
	var peak atomic.Int32

	results := replayCorpusParallel(names, maxWorkers, func(_ string) replayOutcome {
		cur := active.Add(1)
		for {
			p := peak.Load()
			if cur <= p || peak.CompareAndSwap(p, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		return replayOutcome{Verdict: verdictMatch}
	})

	if len(results) != total {
		t.Fatalf("got %d results, want %d", len(results), total)
	}
	for i, r := range results {
		if r.Bundle != names[i] {
			t.Fatalf("result[%d].Bundle = %q, want %q (ordering must be deterministic)", i, r.Bundle, names[i])
		}
		if r.Verdict != verdictMatch {
			t.Fatalf("result[%d].Verdict = %q, want match", i, r.Verdict)
		}
	}
	if p := peak.Load(); p > maxWorkers {
		t.Fatalf("peak concurrency %d exceeded worker bound %d", p, maxWorkers)
	}
	if p := peak.Load(); p < 2 {
		t.Fatalf("expected parallel execution (peak >= 2), got %d", p)
	}
}

func TestVerifyInvalidWorkersFlag(t *testing.T) {
	requireShell(t)
	corpus, agent := fixtureCorpus(t, 1)
	res := runZygSplit(t, nil, "verify", "--corpus", corpus, "--agent", agent, "--workers", "0")
	if res.code != 3 {
		t.Fatalf("exit %d, want 3: %s%s", res.code, res.stdout, res.stderr)
	}
}
