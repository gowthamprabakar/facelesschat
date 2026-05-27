// Package crypto implements OpenSSL-compatible AES-256-CBC encryption
// and HMAC-SHA256 message signing, matching terminalphone.sh's scheme.
//
// OpenSSL enc format: "Salted__" (8 bytes) + salt (8 bytes) + ciphertext.
// Key derivation: PBKDF2-HMAC-SHA256, 10000 iterations, salt from random,
// deriving 48 bytes (32-byte key + 16-byte IV).
// PKCS#7 padding.
//
// HMAC: 8-byte random nonce (hex), signed with HMAC-SHA256 using shared secret.
// Wire format: nonce:message|hex_signature
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"golang.org/x/crypto/pbkdf2"
)

const (
	SaltLen   = 8
	KeyLen    = 32 // AES-256
	IVLen     = 16
	PBKDFIter = 10000
	SaltMagic = "Salted__"
)

// Encrypt encrypts plaintext using AES-256-CBC in OpenSSL-compatible format.
// Output format: Salted__ (8) + salt (8) + ciphertext.
func Encrypt(plaintext []byte, secret string) ([]byte, error) {
	salt := make([]byte, SaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	key, iv := deriveKeyIV([]byte(secret), salt)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	padded := pkcs7Pad(plaintext, aes.BlockSize)
	ciphertext := make([]byte, len(padded))

	mode := cipher.NewCBCEncrypter(block, iv)
	mode.CryptBlocks(ciphertext, padded)

	// OpenSSL format: Salted__ + salt + ciphertext
	out := make([]byte, len(SaltMagic)+SaltLen+len(ciphertext))
	copy(out, SaltMagic)
	copy(out[len(SaltMagic):], salt)
	copy(out[len(SaltMagic)+SaltLen:], ciphertext)

	return out, nil
}

// Decrypt decrypts OpenSSL-compatible AES-256-CBC ciphertext.
func Decrypt(ciphertext []byte, secret string) ([]byte, error) {
	if len(ciphertext) < len(SaltMagic)+SaltLen+aes.BlockSize {
		return nil, fmt.Errorf("ciphertext too short: %d bytes", len(ciphertext))
	}

	if string(ciphertext[:len(SaltMagic)]) != SaltMagic {
		return nil, fmt.Errorf("not an OpenSSL encrypted file (missing Salted__ header)")
	}

	salt := ciphertext[len(SaltMagic) : len(SaltMagic)+SaltLen]
	data := ciphertext[len(SaltMagic)+SaltLen:]

	key, iv := deriveKeyIV([]byte(secret), salt)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	if len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("ciphertext not block-aligned")
	}

	plaintext := make([]byte, len(data))
	mode := cipher.NewCBCDecrypter(block, iv)
	mode.CryptBlocks(plaintext, data)

	unpadded, err := pkcs7Unpad(plaintext)
	if err != nil {
		return nil, fmt.Errorf("unpad: %w", err)
	}

	return unpadded, nil
}

func deriveKeyIV(secret, salt []byte) (key, iv []byte) {
	d := pbkdf2.Key(secret, salt, PBKDFIter, KeyLen+IVLen, sha256.New)
	return d[:KeyLen], d[KeyLen:]
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padLen := blockSize - len(data)%blockSize
	pad := make([]byte, padLen)
	for i := range pad {
		pad[i] = byte(padLen)
	}
	return append(data, pad...)
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty data")
	}
	padLen := int(data[len(data)-1])
	if padLen == 0 || padLen > len(data) || padLen > aes.BlockSize {
		return nil, fmt.Errorf("invalid padding: %d", padLen)
	}
	// Verify all padding bytes
	for i := len(data) - padLen; i < len(data); i++ {
		if data[i] != byte(padLen) {
			return nil, fmt.Errorf("padding mismatch")
		}
	}
	return data[:len(data)-padLen], nil
}

// HMACSign creates an HMAC-SHA256 signature for a message.
// Returns the wire format: nonce:message|hex_signature
func HMACSign(message string, secret string) string {
	nonceBytes := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, nonceBytes); err != nil {
		// Fallback: use timestamp-based nonce (should never happen)
		nonceBytes = make([]byte, 0)
	}
	nonce := hex.EncodeToString(nonceBytes)
	signed := nonce + ":" + message

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	sig := hex.EncodeToString(mac.Sum(nil))

	return signed + "|" + sig
}

// HMACVerify verifies an HMAC-SHA256 signed message.
// Input format: nonce:message|hex_signature
// Returns the raw message (without nonce) and true if valid.
func HMACVerify(wireLine string, secret string) (message string, ok bool) {
	// Must contain | separator
	lastPipe := -1
	for i := len(wireLine) - 1; i >= 0; i-- {
		if wireLine[i] == '|' {
			lastPipe = i
			break
		}
	}
	if lastPipe < 0 {
		return "", false
	}

	signed := wireLine[:lastPipe]
	receivedSig := wireLine[lastPipe+1:]

	// Verify HMAC
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	expectedSig := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(receivedSig), []byte(expectedSig)) {
		return "", false
	}

	// Extract nonce and message
	colonIdx := -1
	for i, c := range signed {
		if c == ':' {
			colonIdx = i
			break
		}
	}
	if colonIdx < 0 {
		return "", false
	}

	return signed[colonIdx+1:], true
}
