package journal_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mindfiredigital/zygote/journal"
)

func TestWrapRandSafe_RecordReplayAndErrors(t *testing.T) {
	// Both nil must return error without panicking.
	if _, err := journal.WrapRandSafe(nil, nil); err == nil {
		t.Fatal("expected error when both recorder and replayer are nil")
	}

	// Record deterministic PRNG sequence.
	rec := journal.NewRecorder()
	rngRec, err := journal.WrapRandSafe(rec, nil)
	if err != nil {
		t.Fatalf("WrapRandSafe record: %v", err)
	}
	want1, want2 := rngRec.Int63(), rngRec.Int63()

	// Replay must produce identical sequence.
	rep := journal.NewReplayer(rec.Entries())
	rngRep, err := journal.WrapRandSafe(nil, rep)
	if err != nil {
		t.Fatalf("WrapRandSafe replay: %v", err)
	}
	if got1, got2 := rngRep.Int63(), rngRep.Int63(); got1 != want1 || got2 != want2 {
		t.Fatalf("replayed RNG mismatch: got (%d, %d), want (%d, %d)", got1, got2, want1, want2)
	}

	// Short seed data (< 8 bytes) must return error, not panic.
	badRep := journal.NewReplayer([]journal.Entry{{Seq: 0, Op: "rand", Key: "seed", Value: []byte{1, 2, 3}}})
	if _, err := journal.WrapRandSafe(nil, badRep); err == nil {
		t.Fatal("expected error for truncated rand seed")
	}
}

func doPost(t *testing.T, client *http.Client, url, body string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Content-Type", "text/plain")
	return client.Do(req)
}

func TestWrapHTTPClient_RecordReplayAndPostBodyDivergence(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("echo:" + string(body)))
	}))
	defer srv.Close()

	// Record POST.
	rec := journal.NewRecorder()
	recClient := srv.Client()
	journal.WrapHTTPClient(recClient, rec, nil)

	resp1, err := doPost(t, recClient, srv.URL+"/api", "payload-A")
	if err != nil {
		t.Fatalf("record POST: %v", err)
	}
	got1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if string(got1) != "echo:payload-A" || calls != 1 {
		t.Fatalf("unexpected record response: %q (calls=%d)", got1, calls)
	}

	// Replay identical POST — server must NOT be called.
	rep := journal.NewReplayer(rec.Entries())
	repClient := srv.Client()
	journal.WrapHTTPClient(repClient, nil, rep)

	resp2, err := doPost(t, repClient, srv.URL+"/api", "payload-A")
	if err != nil {
		t.Fatalf("replay POST: %v", err)
	}
	got2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(got2) != "echo:payload-A" || calls != 1 {
		t.Fatalf("unexpected replay response: %q (calls=%d)", got2, calls)
	}

	// Replay POST with DIFFERENT body must diverge rather than silently returning payload-A's answer.
	rep2 := journal.NewReplayer(rec.Entries())
	repClient2 := srv.Client()
	journal.WrapHTTPClient(repClient2, nil, rep2)
	respDiv, err := doPost(t, repClient2, srv.URL+"/api", "payload-B")
	if respDiv != nil && respDiv.Body != nil {
		_ = respDiv.Body.Close()
	}
	if err == nil {
		t.Fatal("expected divergence when POST body differs on replay")
	}

	// Nil recorder & replayer must return error, not nil-deref panic.
	badClient := &http.Client{}
	journal.WrapHTTPClient(badClient, nil, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/api", nil)
	if err != nil {
		t.Fatal(err)
	}
	respNil, err := badClient.Do(req)
	if respNil != nil && respNil.Body != nil {
		_ = respNil.Body.Close()
	}
	if err == nil {
		t.Fatal("expected error when both recorder and replayer are nil")
	}
}
