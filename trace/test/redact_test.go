package trace_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/mindfiredigital/zygote/internal/redact"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestRedactBundle(t *testing.T) {
	// Create a fake bundle with a secret in effects and a secret in VFS
	store := vfs.NewMemStore()
	r := trace.Record(store)
	_ = r.World().WriteFile("secret.txt", []byte("My token is AKIAIOSFODNN7EXAMPLE !"), 0644)
	r.Step("init")

	_, _ = r.Recorder().Record("model", "q1", func() ([]byte, error) {
		return []byte("I leaked AKIAIOSFODNN7EXAMPLE !!"), nil
	})
	r.Step("step1")

	inBundle := &trace.Bundle{
		Recording: r.Recording(),
		Store:     store,
	}

	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "aws-access-token", Action: redact.ActionRedact},
		},
	}

	cleanBundle, err := trace.RedactBundle(inBundle, policy)
	if err != nil {
		t.Fatal(err)
	}

	if len(cleanBundle.Recording.Effects) != 1 {
		t.Fatal("expected 1 effect")
	}

	effValue := string(cleanBundle.Recording.Effects[0].Value)
	if effValue != "I leaked *** !!" {
		t.Fatalf("effect not redacted correctly: %s", effValue)
	}

	// Verify VFS hash changed
	oldRoot := inBundle.Recording.Steps[1].Root
	newRoot := cleanBundle.Recording.Steps[1].Root
	if oldRoot == newRoot {
		t.Fatal("expected root hash to change after redaction")
	}

	// Verify the hash is valid
	newRootHash, _ := hex.DecodeString(newRoot)
	var h vfs.Hash
	copy(h[:], newRootHash)

	_, ok := cleanBundle.Store.Get(h)
	if !ok {
		t.Fatal("new root object not found in store")
	}
}

func TestRedactBundle_PreservesFidelity(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	_ = r.World().WriteFile("a.txt", []byte("hello"), 0644)
	r.Step("init")

	rec := r.Recording()
	rec.Fidelity = &trace.Fidelity{Tier: "A", Limitations: []string{"one", "two"}}
	in := &trace.Bundle{Recording: rec, Store: store}

	out, err := trace.RedactBundle(in, &redact.Policy{})
	if err != nil {
		t.Fatal(err)
	}

	f := out.Recording.Fidelity
	if f == nil || f.Tier != "A" || len(f.Limitations) != 2 || f.Limitations[0] != "one" || f.Limitations[1] != "two" {
		t.Fatalf("fidelity not preserved: %+v", f)
	}
	if f == in.Recording.Fidelity {
		t.Fatal("Fidelity pointer is aliased")
	}

	// Mutating the output must not affect the input.
	f.Limitations[0] = "changed"
	if in.Recording.Fidelity.Limitations[0] != "one" {
		t.Fatal("Limitations slice is aliased")
	}
}

func TestRedactBundle_NilFidelity(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")

	out, err := trace.RedactBundle(&trace.Bundle{Recording: r.Recording(), Store: store}, &redact.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Recording.Fidelity != nil {
		t.Fatalf("expected nil Fidelity, got %+v", out.Recording.Fidelity)
	}
}

func TestRedactBundle_NestedStepsCDCAndMetadata(t *testing.T) {
	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Set("env", "prod")

	// Write a large CDC-chunked file containing a secret, plus identical subtrees at
	// two different paths where only one path is digest-only.
	cfg := vfs.DefaultCDCConfig()
	big := make([]byte, cfg.Threshold+1024)
	copy(big, []byte("header AKIAIOSFODNN7EXAMPLE "))
	for i := 32; i < len(big); i++ {
		big[i] = 'a'
	}
	if err := r.World().WriteFileChunked("large.txt", big, 0o644, cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.World().WriteFile("keep/same.txt", []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.World().WriteFile("digest/same.txt", []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Step("parent")
	parentN := 0
	if err := r.World().WriteFile("child.txt", []byte("child AKIAIOSFODNN7EXAMPLE"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.StepWithParent("child", "", &parentN)

	rec := r.Recording()
	rec.HashAlgorithm = "blake3"
	rec.Producer = "test-producer"
	in := &trace.Bundle{Recording: rec, Store: store}

	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "aws-access-token", Action: redact.ActionRedact},
			{Path: "digest/*", Action: redact.ActionDigestOnly},
		},
	}

	out, err := trace.RedactBundle(in, policy)
	if err != nil {
		t.Fatalf("RedactBundle failed: %v", err)
	}

	// Preserve manifest metadata and clone Meta map.
	if out.Recording.HashAlgorithm != "blake3" || out.Recording.Producer != "test-producer" {
		t.Fatalf("manifest metadata lost: hash=%q producer=%q", out.Recording.HashAlgorithm, out.Recording.Producer)
	}
	if out.Recording.RedactionApplied == "" {
		t.Fatal("expected RedactionApplied to be set")
	}
	out.Recording.Meta["env"] = "mutated"
	if in.Recording.Meta["env"] != "prod" {
		t.Fatal("Meta map was aliased")
	}

	// Round-trip through ExportFile + ImportFile to verify every step (including nested) and CDC chunk is reachable.
	outZip := t.TempDir() + "/redacted.zip"
	if err := trace.ExportFile(outZip, out.Store, out.Recording); err != nil {
		t.Fatalf("ExportFile redacted bundle: %v", err)
	}
	imported, err := trace.ImportFile(outZip, vfs.NewMemStore())
	if err != nil {
		t.Fatalf("ImportFile redacted bundle: %v", err)
	}

	// Check parent step CDC file was redacted and remains readable.
	var parentHash vfs.Hash
	b, _ := hex.DecodeString(imported.Recording.Steps[0].Root)
	copy(parentHash[:], b)
	pw := vfs.Fork(imported.Store, vfs.Snapshot{Root: parentHash})
	gotBig, err := pw.ReadFile("large.txt")
	if err != nil {
		t.Fatalf("ReadFile redacted CDC file: %v", err)
	}
	if bytes.Contains(gotBig, []byte("AKIAIOSFODNN7EXAMPLE")) {
		t.Fatal("secret leaked in redacted CDC file")
	}
	if !bytes.HasPrefix(gotBig, []byte("header *** ")) {
		t.Fatalf("unexpected redacted CDC prefix: %q", gotBig[:20])
	}

	// Path-aware memoization: keep/same.txt stays "plain", digest/same.txt becomes 64-hex digest.
	keepBytes, err := pw.ReadFile("keep/same.txt")
	if err != nil || string(keepBytes) != "plain" {
		t.Fatalf("keep/same.txt = (%q, %v), want (plain, nil)", keepBytes, err)
	}
	digBytes, err := pw.ReadFile("digest/same.txt")
	if err != nil || len(digBytes) != 64 || string(digBytes) == "plain" {
		t.Fatalf("digest/same.txt = (%q, %v), want 64-hex digest", digBytes, err)
	}

	// Nested child step must also be redacted and reachable.
	if len(imported.Recording.Steps[0].Children) != 1 {
		t.Fatalf("expected 1 child step, got %d", len(imported.Recording.Steps[0].Children))
	}
	var childHash vfs.Hash
	cb, _ := hex.DecodeString(imported.Recording.Steps[0].Children[0].Root)
	copy(childHash[:], cb)
	cw := vfs.Fork(imported.Store, vfs.Snapshot{Root: childHash})
	gotChild, err := cw.ReadFile("child.txt")
	if err != nil || string(gotChild) != "child ***" {
		t.Fatalf("child.txt = (%q, %v), want (child ***, nil)", gotChild, err)
	}
}
