package redact_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/mindfiredigital/zygote/internal/redact"
)

func TestEngineRedact(t *testing.T) {
	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "aws-access-token", Action: redact.ActionRedact},
		},
	}
	engine, err := redact.NewEngine(policy)
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("hello AKIAIOSFODNN7EXAMPLE world")
	res, err := engine.Process("test.txt", content)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(res.Content, []byte("hello *** world")) {
		t.Fatalf("Expected redacted string, got %s", res.Content)
	}
}

func TestEngineFailClosed(t *testing.T) {
	policy := &redact.Policy{} // Empty policy = fail closed
	engine, err := redact.NewEngine(policy)
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("hello AKIAIOSFODNN7EXAMPLE world")
	_, err = engine.Process("test.txt", content)
	if err == nil {
		t.Fatal("Expected error due to fail closed")
	}
}

func TestEnginePathDigestOnly(t *testing.T) {
	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{Path: "*.csv", Action: redact.ActionDigestOnly},
		},
	}
	engine, err := redact.NewEngine(policy)
	if err != nil {
		t.Fatal(err)
	}

	res, err := engine.Process("data.csv", []byte("huge data"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.DigestOnly {
		t.Fatal("Expected DigestOnly to be true")
	}

	// Subdirectory path should also match basename glob *.csv.
	resSub, err := engine.Process("sub/dir/data.csv", []byte("huge data"))
	if err != nil {
		t.Fatal(err)
	}
	if !resSub.DigestOnly {
		t.Fatal("Expected subdir *.csv to match DigestOnly")
	}
}

func TestProcess_UnknownActionFailsClosed(t *testing.T) {
	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "aws-access-token", Action: redact.Action("redcat")}, // typo
		},
	}
	if _, err := redact.NewEngine(policy); err == nil {
		t.Fatal("expected fail-closed error from NewEngine for unrecognized action, got nil")
	}
}

func TestProcess_BlockPrecedenceAndOverlapping(t *testing.T) {
	// AWS key appears BEFORE Stripe key. Stripe is digest-only; AWS has no rule (ActionBlock).
	// Block must take precedence regardless of offset order.
	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "stripe-secret-key", Action: redact.ActionDigestOnly},
		},
	}
	engine, err := redact.NewEngine(policy)
	if err != nil {
		t.Fatal(err)
	}
	// Synthetic Stripe test-mode fixture constructed at runtime to avoid triggering
	// static secret scanners while still exercising the production stripe-secret-key rule.
	syntheticStripeKey := strings.Join([]string{"sk", "test", "0123456789abcdefghijklmn"}, "_")

	// Confirm the synthetic Stripe fixture alone triggers ActionDigestOnly.
	digestRes, err := engine.Process("stripe.txt", []byte("stripe="+syntheticStripeKey))
	if err != nil {
		t.Fatalf("expected ActionDigestOnly for synthetic Stripe fixture, got error: %v", err)
	}
	if !digestRes.DigestOnly {
		t.Fatal("expected synthetic Stripe fixture to trigger ActionDigestOnly")
	}

	payload := []byte("aws=AKIAIOSFODNN7EXAMPLE stripe=" + syntheticStripeKey)
	if _, err := engine.Process("secrets.txt", payload); err == nil {
		t.Fatal("expected ActionBlock to take precedence over ActionDigestOnly")
	}
	// Also test reverse order: DigestOnly finding appears BEFORE Block finding.
	payloadRev := []byte("stripe=" + syntheticStripeKey + " aws=AKIAIOSFODNN7EXAMPLE")
	if _, err := engine.Process("secrets.txt", payloadRev); err == nil {
		t.Fatal("expected ActionBlock to take precedence even when appearing after ActionDigestOnly")
	}

	// Truly overlapping (nested) findings: aws-access-token inside an rsa-private-key PEM block.
	redactAll := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "aws-access-token", Action: redact.ActionRedact},
			{ID: "rsa-private-key", Action: redact.ActionRedact},
		},
	}
	engine2, err := redact.NewEngine(redactAll)
	if err != nil {
		t.Fatal(err)
	}
	overlapPayload := []byte("prefix -----BEGIN PRIVATE KEY-----\nAKIAIOSFODNN7EXAMPLE\n-----END PRIVATE KEY----- suffix")
	res, err := engine2.Process("overlap.txt", overlapPayload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Equal(res.Content, []byte("prefix *** suffix")) {
		t.Fatalf("expected merged single replacement for overlapping findings, got %q", res.Content)
	}
}

func TestProcess_RSAPrivateKeyFullBlock(t *testing.T) {
	policy := &redact.Policy{
		Rules: []redact.PolicyRule{
			{ID: "rsa-private-key", Action: redact.ActionRedact},
			{ID: "pgp-private-key", Action: redact.ActionRedact},
		},
	}
	engine, err := redact.NewEngine(policy)
	if err != nil {
		t.Fatal(err)
	}
	for name, pem := range map[string][]byte{
		"rsa": []byte("before\n-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEAsecretbody123456\n-----END RSA PRIVATE KEY-----\nafter"),
		"ec":  []byte("before\n-----BEGIN EC PRIVATE KEY-----\nMHcCAQEEIsecretbody123456\n-----END EC PRIVATE KEY-----\nafter"),
		"pgp": []byte("before\n-----BEGIN PGP PRIVATE KEY BLOCK-----\nlQdGBGPsecretpgpbody123456\n-----END PGP PRIVATE KEY BLOCK-----\nafter"),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := engine.Process("key", pem)
			if err != nil {
				t.Fatalf("Process failed: %v", err)
			}
			if bytes.Contains(res.Content, []byte("secret")) {
				t.Fatalf("private key body leaked in redacted output: %q", res.Content)
			}
			if !bytes.Equal(res.Content, []byte("before\n***\nafter")) {
				t.Fatalf("expected full private key block redacted, got %q", res.Content)
			}
		})
	}
}

func TestLoadPolicy_RejectsInvalidActionAndGlob(t *testing.T) {
	dir := t.TempDir()
	badActionPath := dir + "/bad_action.yaml"
	if err := writeTestFile(badActionPath, "rules:\n  - id: aws-access-token\n    action: typo\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := redact.LoadPolicy(badActionPath); err == nil {
		t.Fatal("expected LoadPolicy to reject invalid action")
	}

	badGlobPath := dir + "/bad_glob.yaml"
	if err := writeTestFile(badGlobPath, "rules:\n  - path: \"[invalid\"\n    action: block\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := redact.LoadPolicy(badGlobPath); err == nil {
		t.Fatal("expected LoadPolicy to reject invalid glob")
	}

	// Nil policy must not panic and must fail closed.
	eng, err := redact.NewEngine(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Process("f.txt", []byte("AKIAIOSFODNN7EXAMPLE")); err == nil {
		t.Fatal("expected nil policy engine to fail closed")
	}

	// Programmatic invalid policies must be rejected at NewEngine construction time (FR-9.2).
	if _, err := redact.NewEngine(&redact.Policy{
		Rules: []redact.PolicyRule{{ID: "aws-access-token", Action: "typo"}},
	}); err == nil {
		t.Fatal("expected NewEngine to reject invalid action")
	}
	if _, err := redact.NewEngine(&redact.Policy{
		Rules: []redact.PolicyRule{{Path: "[invalid", Action: redact.ActionBlock}},
	}); err == nil {
		t.Fatal("expected NewEngine to reject invalid glob")
	}
}

func writeTestFile(p, content string) error {
	return os.WriteFile(p, []byte(content), 0o600)
}
