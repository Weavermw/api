// Package hrsec protects the handful of employee fields that stop being ordinary
// text the moment they are on screen: a national ID and a bank account number.
//
// Section 12 of the Phase 3 specification sets the rule - AES-GCM for the value,
// an HMAC of it for lookups, and only the last four characters for anybody who
// has not been given hr.employees.view_sensitive. The three forms exist because
// they answer three different questions. The ciphertext answers "what was it",
// for the one person allowed to open the file. The hash answers "have we hired
// this person already", which has to be answerable without decrypting anything,
// because the duplicate check runs against every row in the company. And the
// last four answer "is this the card I think it is" for everybody else.
//
// One key serves both jobs. It is deliberately not the JWT secret: rotating a
// session-signing key is a routine event and rotating the key that locks a
// payroll record to its ciphertext is not, so sharing one would quietly log
// everybody out every time an accountant needed the payroll file reopened.
package hrsec

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SealedPrefix marks a value as encrypted by this package. A field written before
// the rule existed, or by a hand-run script, will not carry it, and Open reports
// that instead of returning garbage.
const SealedPrefix = "v1:"

// keyBytes is the AES-256 key length section 12 asks for.
const keyBytes = 32

var (
	ErrNoKey         = errors.New("HR field encryption key is not configured")
	ErrNotSealed     = errors.New("value is not an encrypted HR field")
	ErrCiphertextBad = errors.New("encrypted HR field is corrupt or was written with a different key")
)

// FieldCipher encrypts and indexes sensitive employee fields.
type FieldCipher struct {
	gcm   cipher.AEAD
	key   []byte
	nonce int
}

// NewFieldCipher builds a cipher from a hex-encoded 32-byte key. An empty key is
// refused rather than quietly defaulted: a deployment that starts with a generated
// key would encrypt today's payroll records with a key it cannot reproduce after a
// restart, which is the same as losing them.
func NewFieldCipher(hexKey string) (*FieldCipher, error) {
	trimmed := strings.TrimSpace(hexKey)
	if trimmed == "" {
		return nil, ErrNoKey
	}

	key, err := hex.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("HR field encryption key must be %d hex characters: %w", keyBytes*2, err)
	}
	if len(key) != keyBytes {
		return nil, fmt.Errorf("HR field encryption key must be exactly %d bytes, got %d", keyBytes, len(key))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return &FieldCipher{gcm: gcm, key: key, nonce: gcm.NonceSize()}, nil
}

// DeriveKey turns any secret into a deterministic 32-byte hex key. It exists for
// development, where requiring a generated key would mean every fresh clone of the
// repository refuses to boot. The caller is expected to say out loud, in a log line,
// that the fallback is in use - see main.go.
func DeriveKey(secret string) string {
	sum := sha256.Sum256([]byte("buildflow-hr-fields|" + secret))
	return hex.EncodeToString(sum[:])
}

// Seal encrypts a value. Empty input stays empty rather than becoming ciphertext
// for nothing: the columns are nullable, and an encrypted empty string would make
// "no national ID on file" and "a national ID exists and is blank" look identical.
func (c *FieldCipher) Seal(plaintext string) (string, error) {
	if c == nil {
		return "", ErrNoKey
	}
	value := strings.TrimSpace(plaintext)
	if value == "" {
		return "", nil
	}

	nonce := make([]byte, c.nonce)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	sealed := c.gcm.Seal(nonce, nonce, []byte(value), nil)
	return SealedPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open decrypts a value back for the one caller with permission to see it.
func (c *FieldCipher) Open(sealed string) (string, error) {
	if c == nil {
		return "", ErrNoKey
	}
	if sealed == "" {
		return "", nil
	}
	if !strings.HasPrefix(sealed, SealedPrefix) {
		return "", ErrNotSealed
	}

	blob, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, SealedPrefix))
	if err != nil {
		return "", ErrCiphertextBad
	}
	if len(blob) < c.nonce {
		return "", ErrCiphertextBad
	}

	nonce, ciphertext := blob[:c.nonce], blob[c.nonce:]
	plain, err := c.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrCiphertextBad
	}
	return string(plain), nil
}

// Hash indexes a value for duplicate detection. It is not a password hash and does
// not pretend to be: the search has to find the same person twice across a whole
// company, so it must be deterministic, and the only defence is that the space of
// national ID numbers is far too large to enumerate usefully.
//
// Normalising first is the part that matters. An HR clerk who types "4-1-2-2" and
// one who types "4122" mean the same ID, and a unique index that treats them as two
// people is a duplicate that got through.
func (c *FieldCipher) Hash(value string) string {
	if c == nil {
		return ""
	}
	normalized := NormalizeIdentifier(value)
	if normalized == "" {
		return ""
	}
	mac := hmac.New(sha256.New, c.key)
	_, _ = mac.Write([]byte(normalized))
	return hex.EncodeToString(mac.Sum(nil))
}

// NormalizeIdentifier collapses the ways one identifier can be written: upper case,
// no spaces, no separators.
func NormalizeIdentifier(value string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(value)) {
		switch r {
		case ' ', '-', '_', '/', '.':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Last4 is what a screen shows to somebody without hr.employees.view_sensitive.
// Counting from the end of the normalised value rather than the raw text keeps the
// four digits stable whether or not the clerk typed a trailing space.
func Last4(value string) string {
	normalized := NormalizeIdentifier(value)
	if len(normalized) < 4 {
		return ""
	}
	return normalized[len(normalized)-4:]
}
