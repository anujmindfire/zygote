package trace

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

var (
	// ErrInvalidSignature indicates signature mismatch or corrupted signature.
	ErrInvalidSignature = errors.New("invalid signature: manifest signature verification failed")
	// ErrNoSignature indicates the bundle does not have a signature when one was expected.
	ErrNoSignature = errors.New("no signature found in bundle")
)

// CanonicalizeManifest serializes the given Recording to canonical JSON according to RFC 8785.
func CanonicalizeManifest(rec Recording) ([]byte, error) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	return CanonicalizeJSON(raw)
}

// CanonicalizeJSON canonicalizes an arbitrary JSON document according to RFC 8785 (JCS):
//  1. Whitespace between tokens is eliminated.
//  2. Object keys are sorted lexicographically by UTF-16 code units (§3.2.3).
//  3. Strings use minimal escaping (\b, \f, \n, \r, \t, \", \\, and \u00xx for other U+0000..U+001F),
//     emitting all other Unicode scalar values >= U+0020 as literal UTF-8 (§3.2.2.2).
//  4. Numbers are serialized per ES6/ECMAScript rules with -0 normalized to 0 (§3.2.2.3).
func CanonicalizeJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("trailing data after JSON value")
	}
	var buf bytes.Buffer
	if err := encodeCanonicalJSON(&buf, val); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func compareUTF16(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

func encodeCanonicalJSON(buf *bytes.Buffer, v any) error {
	switch val := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeCanonicalString(buf, val)
	case json.Number:
		return writeCanonicalNumber(buf, val)
	case float64:
		return writeCanonicalFloat(buf, val)
	case []any:
		buf.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := encodeCanonicalJSON(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		buf.WriteByte('{')
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareUTF16)
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalString(buf, k)
			buf.WriteByte(':')
			if err := encodeCanonicalJSON(buf, val[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return err
		}
		canon, err := CanonicalizeJSON(b)
		if err != nil {
			return err
		}
		buf.Write(canon)
	}
	return nil
}

func writeCanonicalString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r >= 0 && r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

func writeCanonicalNumber(buf *bytes.Buffer, n json.Number) error {
	s := n.String()
	// Per RFC 8785 §3.2.2.3, all JSON numbers are parsed as IEEE 754 binary64
	// and serialized using ECMAScript Number.prototype.toString() rules.
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("invalid JSON number %q: %w", s, err)
	}
	return writeCanonicalFloat(buf, f)
}

func writeCanonicalFloat(buf *bytes.Buffer, f float64) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("non-finite JSON number: %v", f)
	}
	if f == 0 {
		buf.WriteByte('0')
		return nil
	}
	abs := math.Abs(f)
	if abs >= 1e-6 && abs < 1e21 {
		buf.WriteString(strconv.FormatFloat(f, 'f', -1, 64))
		return nil
	}
	// Exponential form per ES6 / RFC 8785 §3.2.2.3: strip leading zeros in exponent.
	raw := strconv.FormatFloat(f, 'e', -1, 64)
	eIdx := strings.IndexByte(raw, 'e')
	if eIdx < 0 {
		buf.WriteString(raw)
		return nil
	}
	mantissa := raw[:eIdx]
	expSign := raw[eIdx+1]
	expDigits := strings.TrimLeft(raw[eIdx+2:], "0")
	if expDigits == "" {
		expDigits = "0"
	}
	buf.WriteString(mantissa)
	buf.WriteByte('e')
	buf.WriteByte(expSign)
	buf.WriteString(expDigits)
	return nil
}

// GenerateKeyPair generates a new Ed25519 public and private key pair.
func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// SignManifest signs the RFC 8785 canonical representation of the Recording using the Ed25519 private key.
func SignManifest(rec Recording, privKey ed25519.PrivateKey) ([]byte, error) {
	if len(privKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid ed25519 private key size: expected %d bytes, got %d", ed25519.PrivateKeySize, len(privKey))
	}
	canon, err := CanonicalizeManifest(rec)
	if err != nil {
		return nil, fmt.Errorf("canonicalizing manifest: %w", err)
	}
	return ed25519.Sign(privKey, canon), nil
}

// VerifyManifest verifies an Ed25519 signature over the canonicalized manifest.
func VerifyManifest(rec Recording, sig []byte, pubKey ed25519.PublicKey) bool {
	if len(pubKey) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	canon, err := CanonicalizeManifest(rec)
	if err != nil {
		return false
	}
	return ed25519.Verify(pubKey, canon, sig)
}

// VerifyManifestBytes verifies an Ed25519 signature over the RFC 8785 canonical form
// of raw manifest JSON bytes, preserving any unknown extension fields in the signed payload.
func VerifyManifestBytes(rawJSON []byte, sig []byte, pubKey ed25519.PublicKey) bool {
	if len(pubKey) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	canon, err := CanonicalizeJSON(rawJSON)
	if err != nil {
		return false
	}
	return ed25519.Verify(pubKey, canon, sig)
}

// LoadPrivateKey loads an Ed25519 private key from a file.
// The file may contain either raw 64-byte private key bytes or a 32-byte seed.
func LoadPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied signing key file path
	if err != nil {
		return nil, err
	}
	if len(data) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(data), nil
	}
	if len(data) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(data), nil
	}
	return nil, fmt.Errorf("invalid ed25519 private key size: expected %d or %d bytes, got %d", ed25519.PrivateKeySize, ed25519.SeedSize, len(data))
}

// LoadPublicKey loads an Ed25519 public key from a file (raw 32 bytes).
func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied public key file path
	if err != nil {
		return nil, err
	}
	if len(data) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid ed25519 public key size: expected %d bytes, got %d", ed25519.PublicKeySize, len(data))
	}
	return ed25519.PublicKey(data), nil
}
