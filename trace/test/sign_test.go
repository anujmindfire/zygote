package trace_test

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func TestCanonicalizeManifest(t *testing.T) {
	rec := trace.Recording{
		Version:  1,
		Producer: "zygote-test/1.0",
		Meta: map[string]string{
			"zebra": "stripes",
			"apple": "fruit",
			"beta":  "second",
		},
	}

	canon1, err := trace.CanonicalizeManifest(rec)
	if err != nil {
		t.Fatalf("CanonicalizeManifest failed: %v", err)
	}

	canon2, err := trace.CanonicalizeManifest(rec)
	if err != nil {
		t.Fatalf("CanonicalizeManifest failed: %v", err)
	}

	if !bytes.Equal(canon1, canon2) {
		t.Fatalf("canonicalization must be deterministic")
	}

	// Verify no arbitrary whitespace exists in output
	if bytes.Contains(canon1, []byte(" : ")) || bytes.Contains(canon1, []byte("\n")) {
		t.Fatalf("canonical JSON must not contain extra formatting whitespace")
	}
}

func TestCanonicalizeManifestRFC8785NoHTMLEscape(t *testing.T) {
	rec := trace.Recording{
		Version:  1,
		Producer: "agent<1>&2",
		Meta: map[string]string{
			"a<b&c>": "x<y&z>",
		},
	}

	canon, err := trace.CanonicalizeManifest(rec)
	if err != nil {
		t.Fatalf("CanonicalizeManifest failed: %v", err)
	}
	for _, forbidden := range [][]byte{[]byte(`\u003c`), []byte(`\u003e`), []byte(`\u0026`)} {
		if bytes.Contains(canon, forbidden) {
			t.Fatalf("RFC 8785 canonical JSON must not HTML-escape %s: %s", forbidden, canon)
		}
	}
	if !bytes.Contains(canon, []byte(`"a<b&c>":"x<y&z>"`)) {
		t.Fatalf("expected literal <, >, & in canonical JSON, got: %s", canon)
	}
}

func TestCanonicalizeJSON_RFC8785FullVectors(t *testing.T) {
	// 1. UTF-16 key ordering (§3.2.3): U+1F600 (UTF-16 0xD83D 0xDE00) must sort BEFORE U+E000 (UTF-16 0xE000),
	// even though UTF-8 byte order puts 0xF0 > 0xEE.
	raw := []byte("{\"\uE000\":1,\"\U0001F600\":2}")
	canon, err := trace.CanonicalizeJSON(raw)
	if err != nil {
		t.Fatalf("CanonicalizeJSON UTF-16: %v", err)
	}
	want := "{\"\U0001F600\":2,\"\uE000\":1}"
	if string(canon) != want {
		t.Fatalf("UTF-16 sort mismatch:\n got: %s\nwant: %s", canon, want)
	}

	// 2. Minimal string escaping (§3.2.2.2): literal U+2028/U+2029, \b and \f (not \u0008/\u000c).
	rawEsc := []byte(`{"s":"\u0008\u000c\u2028\u2029\u0001"}`)
	canonEsc, err := trace.CanonicalizeJSON(rawEsc)
	if err != nil {
		t.Fatalf("CanonicalizeJSON escapes: %v", err)
	}
	wantEsc := "{\"s\":\"\\b\\f\u2028\u2029\\u0001\"}"
	if string(canonEsc) != wantEsc {
		t.Fatalf("escape mismatch:\n got: %q\nwant: %q", string(canonEsc), wantEsc)
	}

	// 3. Number canonicalization (§3.2.2.3): IEEE-754 binary64, -0 -> 0, exponent boundaries.
	rawNum := []byte(`{"negZero":-0.0,"intNegZero":-0,"big":9007199254740993,"expHigh":1e21,"expLow":0.0000001,"trailZero":1.00,"upperExp":1E2}`)
	canonNum, err := trace.CanonicalizeJSON(rawNum)
	if err != nil {
		t.Fatalf("CanonicalizeJSON numbers: %v", err)
	}
	wantNum := `{"big":9007199254740992,"expHigh":1e+21,"expLow":1e-7,"intNegZero":0,"negZero":0,"trailZero":1,"upperExp":100}`
	if string(canonNum) != wantNum {
		t.Fatalf("number mismatch:\n got: %s\nwant: %s", canonNum, wantNum)
	}

	// 3b. Trailing JSON tokens must be rejected.
	if _, err := trace.CanonicalizeJSON([]byte(`{"a":1} {"b":2}`)); err == nil {
		t.Fatal("expected error for trailing JSON tokens")
	}

	// 4. Malformed Ed25519 key lengths must return error/false, never panic.
	rec := trace.Recording{Version: 1}
	if _, err := trace.SignManifest(rec, []byte("short")); err == nil {
		t.Fatal("expected error for short private key")
	}
	if trace.VerifyManifest(rec, []byte("short"), []byte("short")) {
		t.Fatal("expected false for short public key/signature")
	}
	if trace.VerifyManifestBytes([]byte(`{"version":1,"extra":true}`), []byte("short"), []byte("short")) {
		t.Fatal("expected false for short key in VerifyManifestBytes")
	}
}

func TestSignAndVerifyManifest(t *testing.T) {
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}

	rec := trace.Recording{
		Version:  1,
		Producer: "test-agent",
		Steps: []trace.Step{
			{N: 0, Name: "init", Root: "0000000000000000000000000000000000000000000000000000000000000000"},
		},
	}

	sig, err := trace.SignManifest(rec, priv)
	if err != nil {
		t.Fatalf("SignManifest failed: %v", err)
	}
	if len(sig) != ed25519.SignatureSize {
		t.Fatalf("expected signature size %d, got %d", ed25519.SignatureSize, len(sig))
	}

	// Verify valid signature
	if !trace.VerifyManifest(rec, sig, pub) {
		t.Fatalf("VerifyManifest failed on valid signature")
	}

	// Tamper with recording
	tampered := rec
	tampered.Producer = "malicious-agent"
	if trace.VerifyManifest(tampered, sig, pub) {
		t.Fatalf("VerifyManifest should fail on tampered manifest")
	}

	// Corrupt signature
	badSig := make([]byte, len(sig))
	copy(badSig, sig)
	badSig[0] ^= 0xff
	if trace.VerifyManifest(rec, badSig, pub) {
		t.Fatalf("VerifyManifest should fail on corrupt signature")
	}

	// Wrong public key
	otherPub, _, _ := trace.GenerateKeyPair()
	if trace.VerifyManifest(rec, sig, otherPub) {
		t.Fatalf("VerifyManifest should fail with wrong public key")
	}
}

func TestLoadKeys(t *testing.T) {
	tmpDir := t.TempDir()
	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}

	pubPath := filepath.Join(tmpDir, "key.pub")
	privPath := filepath.Join(tmpDir, "key.priv")
	seedPath := filepath.Join(tmpDir, "seed.bin")

	if err := os.WriteFile(pubPath, pub, 0600); err != nil {
		t.Fatalf("writing pubkey: %v", err)
	}
	if err := os.WriteFile(privPath, priv, 0600); err != nil {
		t.Fatalf("writing privkey: %v", err)
	}
	if err := os.WriteFile(seedPath, priv.Seed(), 0600); err != nil {
		t.Fatalf("writing seed: %v", err)
	}

	loadedPub, err := trace.LoadPublicKey(pubPath)
	if err != nil {
		t.Fatalf("LoadPublicKey failed: %v", err)
	}
	if !bytes.Equal(pub, loadedPub) {
		t.Fatalf("loaded pubkey does not match original")
	}

	loadedPriv, err := trace.LoadPrivateKey(privPath)
	if err != nil {
		t.Fatalf("LoadPrivateKey failed: %v", err)
	}
	if !bytes.Equal(priv, loadedPriv) {
		t.Fatalf("loaded privkey does not match original")
	}

	loadedPrivFromSeed, err := trace.LoadPrivateKey(seedPath)
	if err != nil {
		t.Fatalf("LoadPrivateKey from seed failed: %v", err)
	}
	if !bytes.Equal(priv, loadedPrivFromSeed) {
		t.Fatalf("loaded privkey from seed does not match original")
	}

	// Test invalid sizes
	badKeyPath := filepath.Join(tmpDir, "bad.key")
	if err := os.WriteFile(badKeyPath, []byte("short"), 0600); err != nil {
		t.Fatalf("writing bad key: %v", err)
	}
	if _, err := trace.LoadPublicKey(badKeyPath); err == nil {
		t.Fatalf("expected error for invalid public key size")
	}
	if _, err := trace.LoadPrivateKey(badKeyPath); err == nil {
		t.Fatalf("expected error for invalid private key size")
	}
}

func TestBundleSignAndVerify(t *testing.T) {
	tmpDir := t.TempDir()
	bundlePath := filepath.Join(tmpDir, "signed_run.zip")

	pub, priv, err := trace.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}

	store := vfs.NewMemStore()
	r := trace.Record(store)
	r.Step("init")
	if err := r.World().WriteFile("test.txt", []byte("hello signed world"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	r.Step("signed_step")
	rec := r.Recording()
	rec.Producer = "signed-test"

	// Export signed file
	if err := trace.ExportSignedFile(bundlePath, store, rec, priv); err != nil {
		t.Fatalf("ExportSignedFile failed: %v", err)
	}

	// 1. Verify bundle with matching public key
	importStore := vfs.NewMemStore()
	bundle, err := trace.ImportVerifiedFile(bundlePath, importStore, pub)
	if err != nil {
		t.Fatalf("ImportVerifiedFile failed: %v", err)
	}
	if !bundle.Verified {
		t.Fatalf("expected bundle to be marked Verified")
	}
	if len(bundle.Signature) != ed25519.SignatureSize {
		t.Fatalf("expected signature of length %d, got %d", ed25519.SignatureSize, len(bundle.Signature))
	}

	// 2. Import without public key (unverified but valid integrity)
	bundleUnverified, err := trace.ImportFile(bundlePath, vfs.NewMemStore())
	if err != nil {
		t.Fatalf("ImportFile failed: %v", err)
	}
	if bundleUnverified.Verified {
		t.Fatalf("expected bundle without verify key to NOT be marked Verified")
	}
	if len(bundleUnverified.Signature) != ed25519.SignatureSize {
		t.Fatalf("expected signature preserved even when unverified")
	}

	// 3. Verify with wrong public key (store must remain empty)
	wrongPub, _, _ := trace.GenerateKeyPair()
	wrongStore := vfs.NewMemStore()
	_, err = trace.ImportVerifiedFile(bundlePath, wrongStore, wrongPub)
	if err != trace.ErrInvalidSignature {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}
	if objs, _ := wrongStore.Objects(); len(objs) != 0 {
		t.Fatalf("expected 0 objects stored after invalid signature, got %d", len(objs))
	}

	// 4. Verify unsigned bundle with public key returns ErrNoSignature (store must remain empty)
	unsignedPath := filepath.Join(tmpDir, "unsigned_run.zip")
	if err := trace.ExportFile(unsignedPath, store, rec); err != nil {
		t.Fatalf("ExportFile failed: %v", err)
	}
	unsignedStore := vfs.NewMemStore()
	_, err = trace.ImportVerifiedFile(unsignedPath, unsignedStore, pub)
	if err != trace.ErrNoSignature {
		t.Fatalf("expected ErrNoSignature, got %v", err)
	}
	if objs, _ := unsignedStore.Objects(); len(objs) != 0 {
		t.Fatalf("expected 0 objects stored after missing signature, got %d", len(objs))
	}

	// 5. Tampered bundle: modify trace.json in zip (store must remain empty)
	tamperedPath := filepath.Join(tmpDir, "tampered_run.zip")
	tamperZip(t, bundlePath, tamperedPath, "trace.json", func(data []byte) []byte {
		return bytes.Replace(data, []byte("signed-test"), []byte("hacked-test"), 1)
	})

	tamperedStore := vfs.NewMemStore()
	_, err = trace.ImportVerifiedFile(tamperedPath, tamperedStore, pub)
	if err != trace.ErrInvalidSignature {
		t.Fatalf("expected ErrInvalidSignature on tampered manifest, got %v", err)
	}
	if objs, _ := tamperedStore.Objects(); len(objs) != 0 {
		t.Fatalf("expected 0 objects stored after tampered manifest signature failure, got %d", len(objs))
	}
}

func tamperZip(t *testing.T, src, dst, targetEntry string, mutate func([]byte) []byte) {
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatalf("open src zip: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("close src zip: %v", err)
		}
	}()

	out, err := os.Create(dst) //nolint:gosec // test writes tampered zip to t.TempDir()
	if err != nil {
		t.Fatalf("create dst zip: %v", err)
	}
	defer func() {
		if err := out.Close(); err != nil {
			t.Errorf("close dst zip: %v", err)
		}
	}()

	zw := zip.NewWriter(out)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		if cerr := rc.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}

		if f.Name == targetEntry {
			data = mutate(data)
		}

		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatalf("create entry %s in dst: %v", f.Name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write entry %s in dst: %v", f.Name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close dst zip: %v", err)
	}
}
