package cli_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
)

type panicTransport struct{}

func (panicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, errors.New("outbound network call attempted during replay: " + req.URL.String())
}

// TestReplayAirGapZeroNetwork verifies SRS NFR-4.5 and PR-1:
// replay makes zero outbound network connections.
func TestReplayAirGapZeroNetwork(t *testing.T) {
	// 1. Go library HTTP wrapper never invokes the underlying RoundTripper on replay.
	rec := journal.NewRecorder()
	stub := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("offline-body")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	journal.WrapHTTPClient(stub, rec, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/api", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := stub.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	rep := journal.NewReplayer(rec.Entries())
	airGapClient := &http.Client{Transport: panicTransport{}}
	journal.WrapHTTPClient(airGapClient, nil, rep)
	req2, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/api", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := airGapClient.Do(req2)
	if err != nil {
		t.Fatalf("replay HTTP call must not touch network: %v", err)
	}
	body, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body) != "offline-body" {
		t.Fatalf("replayed body = %q, want offline-body", body)
	}

	// 2. CLI replay succeeds with blackholed proxy env and, when permitted on Linux,
	// inside an isolated network namespace (`unshare -rn`) with zero network interfaces.
	requireShell(t)
	bundle := replayFixture(t)
	good := fakeAgent(t, "effect|model|k|"+b64Ok, "step|plan", "step|act")

	blackholeEnv := []string{
		"HTTP_PROXY=http://127.0.0.1:1",
		"HTTPS_PROXY=http://127.0.0.1:1",
		"ALL_PROXY=http://127.0.0.1:1",
		"NO_PROXY=",
	}
	if res := runZygSplit(t, blackholeEnv, "replay", bundle, "--agent", good); res.code != 0 {
		t.Fatalf("blackholed-proxy replay failed (exit %d): %s%s", res.code, res.stdout, res.stderr)
	}

	if runtime.GOOS == "linux" {
		if unshare, err := exec.LookPath("unshare"); err == nil {
			if err := exec.CommandContext(context.Background(), unshare, "-rn", "true").Run(); err == nil { //nolint:gosec
				cmd := exec.CommandContext(context.Background(), unshare, "-rn", zygBinary, "replay", bundle, "--agent", good) //nolint:gosec
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("air-gapped network namespace replay failed: %v\n%s", err, out)
				}
			}
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
