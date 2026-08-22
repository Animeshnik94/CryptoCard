// Package crypto holds the cryptographic primitives the service relies on:
// password hashing, opaque token generation and constant-time comparison.
package crypto

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Errors returned by password verification.
var (
	// ErrMismatchedPassword means the password does not match the hash. It is
	// deliberately indistinguishable from "user not found" at the API layer,
	// so an attacker cannot enumerate registered emails.
	ErrMismatchedPassword = errors.New("crypto: password does not match hash")

	// ErrInvalidHashFormat means the stored hash is not a valid PHC string.
	ErrInvalidHashFormat = errors.New("crypto: hash is not in PHC argon2id format")

	// ErrIncompatibleVersion means the hash was produced by a newer argon2.
	ErrIncompatibleVersion = errors.New("crypto: incompatible argon2 version")
)

// Argon2Params are the cost parameters for hashing.
//
// They are embedded in every hash, so raising them later does not invalidate
// existing passwords: an old hash still verifies with its own parameters and
// NeedsRehash reports that it should be upgraded on next successful login.
type Argon2Params struct {
	Memory      uint32 // KiB
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultArgon2Params follows the OWASP Password Storage Cheat Sheet
// recommendation for Argon2id (46 MiB / 1 iteration is the documented minimum;
// 64 MiB / 3 iterations gives headroom without a noticeable login delay).
func DefaultArgon2Params() Argon2Params {
	return Argon2Params{
		Memory:      64 * 1024,
		Iterations:  3,
		Parallelism: 2,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// PasswordHasher hashes and verifies passwords with Argon2id.
type PasswordHasher struct {
	params Argon2Params
}

// NewPasswordHasher builds a hasher. Zero-valued fields in params fall back to
// the documented defaults rather than producing a dangerously weak hash.
func NewPasswordHasher(params Argon2Params) *PasswordHasher {
	defaults := DefaultArgon2Params()
	if params.Memory == 0 {
		params.Memory = defaults.Memory
	}
	if params.Iterations == 0 {
		params.Iterations = defaults.Iterations
	}
	if params.Parallelism == 0 {
		params.Parallelism = defaults.Parallelism
	}
	if params.SaltLength == 0 {
		params.SaltLength = defaults.SaltLength
	}
	if params.KeyLength == 0 {
		params.KeyLength = defaults.KeyLength
	}
	return &PasswordHasher{params: params}
}

// Hash derives an Argon2id hash and encodes it as a PHC string:
//
//	$argon2id$v=19$m=65536,t=3,p=2$<b64 salt>$<b64 hash>
//
// The salt is random per password and the parameters travel with the hash, so
// the database row is fully self-describing.
func (h *PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, h.params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("crypto: read salt: %w", err)
	}

	digest := argon2.IDKey(
		[]byte(password),
		salt,
		h.params.Iterations,
		h.params.Memory,
		h.params.Parallelism,
		h.params.KeyLength,
	)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		h.params.Memory,
		h.params.Iterations,
		h.params.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(digest),
	), nil
}

// Verify reports whether password matches encodedHash.
//
// The comparison is constant time: a timing difference between "wrong on the
// first byte" and "wrong on the last byte" is enough to recover a hash.
func (h *PasswordHasher) Verify(password, encodedHash string) error {
	params, salt, wantDigest, err := decodeHash(encodedHash)
	if err != nil {
		return err
	}

	gotDigest := argon2.IDKey(
		[]byte(password),
		salt,
		params.Iterations,
		params.Memory,
		params.Parallelism,
		uint32(len(wantDigest)),
	)

	if subtle.ConstantTimeCompare(gotDigest, wantDigest) != 1 {
		return ErrMismatchedPassword
	}
	return nil
}

// NeedsRehash reports whether a stored hash was produced with weaker
// parameters than the ones now configured. Call it after a successful login
// and transparently re-hash, so cost upgrades roll out without a password
// reset campaign.
func (h *PasswordHasher) NeedsRehash(encodedHash string) bool {
	params, _, _, err := decodeHash(encodedHash)
	if err != nil {
		// An unparseable hash must be replaced regardless.
		return true
	}
	return params.Memory < h.params.Memory ||
		params.Iterations < h.params.Iterations ||
		params.Parallelism < h.params.Parallelism
}

// decodeHash parses a PHC-formatted argon2id string back into its parts.
func decodeHash(encodedHash string) (Argon2Params, []byte, []byte, error) {
	var params Argon2Params

	parts := strings.Split(encodedHash, "$")
	// A well-formed PHC string splits into ["", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash].
	if len(parts) != 6 {
		return params, nil, nil, ErrInvalidHashFormat
	}
	if parts[1] != "argon2id" {
		return params, nil, nil, ErrInvalidHashFormat
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return params, nil, nil, ErrInvalidHashFormat
	}
	if version != argon2.Version {
		return params, nil, nil, ErrIncompatibleVersion
	}

	if _, err := fmt.Sscanf(
		parts[3], "m=%d,t=%d,p=%d",
		&params.Memory, &params.Iterations, &params.Parallelism,
	); err != nil {
		return params, nil, nil, ErrInvalidHashFormat
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return params, nil, nil, ErrInvalidHashFormat
	}
	params.SaltLength = uint32(len(salt))

	digest, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil {
		return params, nil, nil, ErrInvalidHashFormat
	}
	params.KeyLength = uint32(len(digest))

	return params, salt, digest, nil
}
