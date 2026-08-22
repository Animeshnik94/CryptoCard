package crypto

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
)

// opaqueTokenBytes is the entropy of a refresh token. 32 bytes (256 bits) puts
// a guessing attack far beyond reach even with unlimited attempts.
const opaqueTokenBytes = 32

// NewOpaqueToken returns a cryptographically random, URL-safe token.
//
// Refresh tokens are deliberately opaque rather than JWTs: an opaque token can
// be revoked the instant it is stolen, whereas a self-contained JWT stays
// valid until it expires no matter what the server decides.
func NewOpaqueToken() (string, error) {
	buf := make([]byte, opaqueTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("crypto: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// TokenHasher turns an opaque token into the value stored in the database.
//
// It uses HMAC-SHA256 with a server-side pepper rather than a bare hash. A
// plain SHA-256 of a token is reversible by lookup once an attacker has the
// database; with a pepper that lives only in the environment, a stolen dump
// alone is useless.
type TokenHasher struct {
	pepper []byte
}

// NewTokenHasher builds a hasher from the configured secret.
func NewTokenHasher(pepper string) *TokenHasher {
	return &TokenHasher{pepper: []byte(pepper)}
}

// Hash returns the storable digest of a token.
func (h *TokenHasher) Hash(token string) []byte {
	mac := hmac.New(sha256.New, h.pepper)
	// hash.Hash.Write never returns an error, per its documented contract.
	mac.Write([]byte(token))
	return mac.Sum(nil)
}

// Equal reports whether a presented token matches a stored digest, in constant
// time.
func (h *TokenHasher) Equal(token string, storedDigest []byte) bool {
	return subtle.ConstantTimeCompare(h.Hash(token), storedDigest) == 1
}

// HashRequestBody returns the SHA-256 of a request body, used to detect an
// idempotency key being reused with different content.
func HashRequestBody(body []byte) []byte {
	sum := sha256.Sum256(body)
	return sum[:]
}

// ConstantTimeEqualString compares two strings without leaking their contents
// through timing. Use it for webhook signatures and similar secrets.
func ConstantTimeEqualString(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// VerifyHMACSHA256 checks a hex- or base64-independent raw signature against a
// payload. Providers deliver the signature in their own encoding, so callers
// decode first and pass raw bytes here.
func VerifyHMACSHA256(secret, payload, signature []byte) bool {
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	return hmac.Equal(mac.Sum(nil), signature)
}
