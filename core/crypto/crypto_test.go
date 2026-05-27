package crypto

import (
	"crypto/rand"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	plain := []byte("hello world from terminalphone")
	secret := "test-secret-123"

	enc, err := Encrypt(plain, secret)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	dec, err := Decrypt(enc, secret)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}

	if string(dec) != string(plain) {
		t.Fatalf("round-trip mismatch: got %q, want %q", dec, plain)
	}
}

func TestWrongSecret(t *testing.T) {
	plain := []byte("sensitive data")
	enc, err := Encrypt(plain, "correct-secret")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	dec, err := Decrypt(enc, "wrong-secret")
	if err == nil {
		t.Fatalf("expected error with wrong secret, got nil")
	}
	if dec != nil {
		t.Fatalf("expected nil output with wrong secret, got %q", dec)
	}
}

func TestCorruptedCiphertext(t *testing.T) {
	plain := []byte("important message")
	enc, err := Encrypt(plain, "secret")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	// Flip a byte in the middle (after header, in the ciphertext).
	if len(enc) > 20 {
		enc[20] ^= 0xFF
	}

	_, err = Decrypt(enc, "secret")
	if err == nil {
		t.Fatalf("expected error with corrupted ciphertext, got nil")
	}
}

func TestShortCiphertext(t *testing.T) {
	_, err := Decrypt([]byte("short"), "secret")
	if err == nil {
		t.Fatalf("expected error with short ciphertext, got nil")
	}
}

func TestNotSaltedHeader(t *testing.T) {
	_, err := Decrypt([]byte("NotSalted__garbage-data-here-more"), "secret")
	if err == nil {
		t.Fatalf("expected error with missing Salted__ header, got nil")
	}

	_, err = Decrypt(make([]byte, 32), "secret")
	if err == nil {
		t.Fatalf("expected error with missing Salted__ header (random bytes), got nil")
	}
}

func TestEmptyPlaintext(t *testing.T) {
	enc, err := Encrypt([]byte{}, "secret")
	if err != nil {
		t.Fatalf("encrypt empty: %v", err)
	}

	dec, err := Decrypt(enc, "secret")
	if err != nil {
		t.Fatalf("decrypt empty: %v", err)
	}

	if len(dec) != 0 {
		t.Fatalf("expected empty output, got %d bytes", len(dec))
	}
}

func TestLargePlaintext(t *testing.T) {
	plain := make([]byte, 1024*1024) // 1 MB
	if _, err := rand.Read(plain); err != nil {
		t.Fatalf("generate random: %v", err)
	}

	enc, err := Encrypt(plain, "secret")
	if err != nil {
		t.Fatalf("encrypt 1MB: %v", err)
	}

	dec, err := Decrypt(enc, "secret")
	if err != nil {
		t.Fatalf("decrypt 1MB: %v", err)
	}

	if len(dec) != len(plain) {
		t.Fatalf("size mismatch: got %d, want %d", len(dec), len(plain))
	}
	for i := range plain {
		if dec[i] != plain[i] {
			t.Fatalf("byte mismatch at offset %d", i)
		}
	}
}

func TestSaltedHeaderFormat(t *testing.T) {
	enc, err := Encrypt([]byte("test"), "secret")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	saltMagic := "Salted__"
	if string(enc[:len(saltMagic)]) != saltMagic {
		t.Fatalf("missing Salted__ prefix: got %q", enc[:16])
	}

	salt := enc[len(saltMagic) : len(saltMagic)+8]
	if len(salt) != 8 {
		t.Fatalf("salt should be 8 bytes, got %d", len(salt))
	}

	// Encrypting twice should produce different outputs (different salts).
	enc2, _ := Encrypt([]byte("test"), "secret")
	if string(enc) == string(enc2) {
		t.Fatalf("two encryptions produced identical output (salt reuse?)")
	}
}

func TestHMACSignAndVerify(t *testing.T) {
	msg := "ID:test-onion.onion"
	secret := "hmac-secret"

	signed := HMACSign(msg, secret)
	if signed == msg {
		t.Fatalf("HMACSign returned original message unchanged")
	}

	verified, ok := HMACVerify(signed, secret)
	if !ok {
		t.Fatalf("HMACVerify failed for valid signature")
	}
	if verified != msg {
		t.Fatalf("HMACVerify returned wrong message: got %q, want %q", verified, msg)
	}
}

func TestHMACWrongSecret(t *testing.T) {
	msg := "MSG:some-data"
	signed := HMACSign(msg, "secret-A")

	_, ok := HMACVerify(signed, "secret-B")
	if ok {
		t.Fatalf("HMACVerify should fail with wrong secret")
	}
}

func TestHMACTamperedMessage(t *testing.T) {
	msg := "MSG:original-content"
	signed := HMACSign(msg, "secret")

	// Tamper with the message part (before the | sign).
	pipeIdx := 0
	for i := len(signed) - 1; i >= 0; i-- {
		if signed[i] == '|' {
			pipeIdx = i
			break
		}
	}
	tampered := signed[:pipeIdx-2] + "XX" + signed[pipeIdx:]

	_, ok := HMACVerify(tampered, "secret")
	if ok {
		t.Fatalf("HMACVerify should reject tampered message")
	}
}

func TestHMACVerifyGarbage(t *testing.T) {
	_, ok := HMACVerify("garbage-without-pipe", "secret")
	if ok {
		t.Fatalf("HMACVerify should reject garbage input")
	}

	_, ok = HMACVerify("no-pipe|but-still-invalid", "secret")
	if ok {
		t.Fatalf("HMACVerify should reject input without nonce:message format")
	}
}

func TestHMACDeterministic(t *testing.T) {
	// Two signs of the same message should use different nonces.
	msg := "test-message"
	s1 := HMACSign(msg, "secret")
	s2 := HMACSign(msg, "secret")
	if s1 == s2 {
		t.Fatalf("two HMACSign calls produced identical output (nonce reuse?)")
	}
}

func TestEncryptDecryptVariousSizes(t *testing.T) {
	sizes := []int{1, 15, 16, 17, 31, 32, 33, 255, 256, 257, 1023, 1024, 1025}
	for _, sz := range sizes {
		plain := make([]byte, sz)
		rand.Read(plain)
		enc, err := Encrypt(plain, "secret")
		if err != nil {
			t.Fatalf("encrypt %d bytes: %v", sz, err)
		}
		dec, err := Decrypt(enc, "secret")
		if err != nil {
			t.Fatalf("decrypt %d bytes: %v", sz, err)
		}
		if len(dec) != sz {
			t.Fatalf("size %d: got %d bytes back", sz, len(dec))
		}
	}
}

func TestBlockAlignment(t *testing.T) {
	// PKCS#7 padding ensures ciphertext is block-aligned.
	enc, err := Encrypt([]byte("hello"), "secret")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	// OpenSSL header is 16 bytes (Salted__ + 8-byte salt).
	ciphertextLen := len(enc) - 16
	if ciphertextLen%16 != 0 {
		t.Fatalf("ciphertext not block-aligned: %d mod 16 = %d", ciphertextLen, ciphertextLen%16)
	}
}
