package envelope

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("手机上一个链接：https://example.com/repo")
	aad := []byte("item|t1|id1")

	sealed, err := Seal(key, plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("ciphertext contains plaintext")
	}

	got, err := Open(key, sealed, aad)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("roundtrip mismatch: %q", got)
	}
}

func TestOpenRejectsTamperedCiphertext(t *testing.T) {
	key, _ := NewKey()
	sealed, _ := Seal(key, []byte("secret"), []byte("aad"))

	sealed[len(sealed)-1] ^= 0x01
	if _, err := Open(key, sealed, []byte("aad")); err != ErrOpen {
		t.Fatalf("expected ErrOpen, got %v", err)
	}
}

func TestOpenRejectsWrongAAD(t *testing.T) {
	key, _ := NewKey()
	sealed, _ := Seal(key, []byte("secret"), []byte("item|t1|id1"))

	if _, err := Open(key, sealed, []byte("item|t1|id2")); err != ErrOpen {
		t.Fatalf("expected ErrOpen for mismatched AAD, got %v", err)
	}
}

func TestSealIsNonDeterministic(t *testing.T) {
	key, _ := NewKey()
	a, _ := Seal(key, []byte("same"), nil)
	b, _ := Seal(key, []byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two seals produced identical ciphertext; nonce reuse")
	}
}

func TestBadKeySize(t *testing.T) {
	if _, err := Seal([]byte("short"), []byte("x"), nil); err != ErrKeySize {
		t.Fatalf("expected ErrKeySize, got %v", err)
	}
}

func TestParseKey(t *testing.T) {
	raw := bytes.Repeat([]byte{0xab}, KeySize)

	if _, err := ParseKey(hex.EncodeToString(raw)); err != nil {
		t.Fatalf("hex: %v", err)
	}
	if _, err := ParseKey(base64.StdEncoding.EncodeToString(raw)); err != nil {
		t.Fatalf("base64: %v", err)
	}
	if _, err := ParseKey(base64.RawURLEncoding.EncodeToString(raw)); err != nil {
		t.Fatalf("base64url: %v", err)
	}
	if _, err := ParseKey("too-short"); err == nil {
		t.Fatal("expected error for short key")
	}
}

func TestHashTokenIsStableAndOpaque(t *testing.T) {
	tok, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	h1, h2 := HashToken(tok), HashToken(tok)
	if h1 != h2 {
		t.Fatal("hash is not stable")
	}
	if len(h1) != 64 {
		t.Fatalf("expected 64 hex chars, got %d", len(h1))
	}
	if bytes.Contains([]byte(h1), []byte(tok)) {
		t.Fatal("token appears inside its hash")
	}
}
