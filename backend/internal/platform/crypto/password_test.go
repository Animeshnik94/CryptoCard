package crypto

import (
	"errors"
	"strings"
	"testing"
)

// testParams keep the cost low enough for a fast test suite while staying
// above the minimums the production configuration enforces.
func testParams() Argon2Params {
	return Argon2Params{
		Memory:      19456,
		Iterations:  2,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
}

func TestPasswordHashAndVerify(t *testing.T) {
	hasher := NewPasswordHasher(testParams())
	const password = "correct horse battery staple 42"

	hash, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}

	if err := hasher.Verify(password, hash); err != nil {
		t.Errorf("the correct password did not verify: %v", err)
	}

	if err := hasher.Verify("wrong password", hash); !errors.Is(err, ErrMismatchedPassword) {
		t.Errorf("wrong password produced %v, want ErrMismatchedPassword", err)
	}
}

// TestPasswordHashIsSalted checks that the same password hashes differently
// every time. Without a per-password salt, identical passwords are visible as
// identical hashes and one rainbow table breaks every account at once.
func TestPasswordHashIsSalted(t *testing.T) {
	hasher := NewPasswordHasher(testParams())
	const password = "the same password twice"

	first, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("first Hash failed: %v", err)
	}
	second, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("second Hash failed: %v", err)
	}

	if first == second {
		t.Error("hashing the same password twice produced identical output; the salt is not random")
	}

	// Both must still verify.
	if err := hasher.Verify(password, first); err != nil {
		t.Errorf("first hash did not verify: %v", err)
	}
	if err := hasher.Verify(password, second); err != nil {
		t.Errorf("second hash did not verify: %v", err)
	}
}

// TestPasswordHashFormat checks the PHC encoding, which is what lets the cost
// parameters travel with the hash.
func TestPasswordHashFormat(t *testing.T) {
	hasher := NewPasswordHasher(testParams())

	hash, err := hasher.Hash("some password value")
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}

	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Errorf("hash does not start with the argon2id PHC prefix: %s", hash)
	}
	if parts := strings.Split(hash, "$"); len(parts) != 6 {
		t.Errorf("hash has %d PHC segments, want 6: %s", len(parts), hash)
	}
	if !strings.Contains(hash, "m=19456,t=2,p=1") {
		t.Errorf("hash does not carry its cost parameters: %s", hash)
	}
}

// TestVerifyRejectsMalformedHash checks that a corrupted database value fails
// closed rather than accepting any password.
func TestVerifyRejectsMalformedHash(t *testing.T) {
	hasher := NewPasswordHasher(testParams())

	malformed := []string{
		"",
		"not a hash",
		"$argon2id$v=19$m=19456,t=2,p=1$onlyfoursegments",
		"$bcrypt$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=99$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$bad-params$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=19456,t=2,p=1$!!!notbase64!!!$aGFzaA",
	}

	for _, hash := range malformed {
		if err := hasher.Verify("any password", hash); err == nil {
			t.Errorf("Verify accepted a malformed hash %q", hash)
		}
	}
}

// TestNeedsRehash checks the transparent cost upgrade path.
func TestNeedsRehash(t *testing.T) {
	weak := NewPasswordHasher(Argon2Params{
		Memory: 19456, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32,
	})
	strong := NewPasswordHasher(Argon2Params{
		Memory: 65536, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32,
	})

	weakHash, err := weak.Hash("a password")
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}

	if !strong.NeedsRehash(weakHash) {
		t.Error("a hash below the configured cost was not flagged for rehashing")
	}
	if weak.NeedsRehash(weakHash) {
		t.Error("a hash at the configured cost was flagged for rehashing")
	}
	if !strong.NeedsRehash("garbage") {
		t.Error("an unparseable hash was not flagged for rehashing")
	}

	// A hash stronger than the current configuration must be left alone.
	strongHash, err := strong.Hash("a password")
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}
	if weak.NeedsRehash(strongHash) {
		t.Error("a stronger-than-configured hash was flagged for downgrade")
	}
}

// TestHasherRejectsWeakParams checks that zero values fall back to the safe
// defaults instead of producing a trivially crackable hash.
func TestHasherRejectsWeakParams(t *testing.T) {
	hasher := NewPasswordHasher(Argon2Params{})

	hash, err := hasher.Hash("a password")
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}

	defaults := DefaultArgon2Params()
	params, _, _, err := decodeHash(hash)
	if err != nil {
		t.Fatalf("decodeHash failed: %v", err)
	}
	if params.Memory != defaults.Memory {
		t.Errorf("memory = %d, want the default %d", params.Memory, defaults.Memory)
	}
	if params.Iterations != defaults.Iterations {
		t.Errorf("iterations = %d, want the default %d", params.Iterations, defaults.Iterations)
	}
}

// TestOpaqueTokenIsUnique checks the entropy of refresh tokens.
func TestOpaqueTokenIsUnique(t *testing.T) {
	const samples = 1000
	seen := make(map[string]struct{}, samples)

	for i := 0; i < samples; i++ {
		token, err := NewOpaqueToken()
		if err != nil {
			t.Fatalf("NewOpaqueToken failed: %v", err)
		}
		if _, duplicate := seen[token]; duplicate {
			t.Fatalf("token collision after %d samples", i)
		}
		// 32 random bytes in base64url without padding is 43 characters.
		if len(token) != 43 {
			t.Errorf("token length = %d, want 43", len(token))
		}
		seen[token] = struct{}{}
	}
}

// TestTokenHasherIsDeterministicAndPeppered checks that the same token always
// hashes the same way, but that a different pepper produces a different digest.
func TestTokenHasherIsDeterministicAndPeppered(t *testing.T) {
	token, err := NewOpaqueToken()
	if err != nil {
		t.Fatalf("NewOpaqueToken failed: %v", err)
	}

	hasher := NewTokenHasher("a-server-side-pepper")

	first := hasher.Hash(token)
	second := hasher.Hash(token)
	if string(first) != string(second) {
		t.Error("hashing the same token twice produced different digests")
	}
	if !hasher.Equal(token, first) {
		t.Error("Equal rejected a token against its own digest")
	}

	other, err := NewOpaqueToken()
	if err != nil {
		t.Fatalf("NewOpaqueToken failed: %v", err)
	}
	if hasher.Equal(other, first) {
		t.Error("Equal accepted a different token")
	}

	// The pepper is what makes a stolen database dump useless on its own.
	attacker := NewTokenHasher("a-different-pepper")
	if string(attacker.Hash(token)) == string(first) {
		t.Error("a different pepper produced the same digest")
	}
}

// TestVerifyHMACSHA256 checks webhook signature verification.
func TestVerifyHMACSHA256(t *testing.T) {
	secret := []byte("webhook-signing-secret")
	payload := []byte(`{"event":"deposit.confirmed","amount":"500.00"}`)

	hasher := NewTokenHasher(string(secret))
	signature := hasher.Hash(string(payload))

	if !VerifyHMACSHA256(secret, payload, signature) {
		t.Error("a valid signature was rejected")
	}

	// A tampered payload must fail: this is what stops a forged webhook from
	// crediting an arbitrary balance.
	tampered := []byte(`{"event":"deposit.confirmed","amount":"500000.00"}`)
	if VerifyHMACSHA256(secret, tampered, signature) {
		t.Error("a tampered payload passed signature verification")
	}

	if VerifyHMACSHA256([]byte("wrong-secret"), payload, signature) {
		t.Error("a signature verified against the wrong secret")
	}
}

// TestHashRequestBody checks the idempotency fingerprint.
func TestHashRequestBody(t *testing.T) {
	body := []byte(`{"amount":"100.00","currency":"EUR"}`)

	first := HashRequestBody(body)
	if len(first) != 32 {
		t.Errorf("digest length = %d, want 32 (SHA-256)", len(first))
	}
	if string(HashRequestBody(body)) != string(first) {
		t.Error("hashing the same body twice produced different digests")
	}

	// A different amount with the same idempotency key must be detectable.
	different := HashRequestBody([]byte(`{"amount":"100.01","currency":"EUR"}`))
	if string(different) == string(first) {
		t.Error("two different bodies produced the same digest")
	}
}

// BenchmarkPasswordHash records the login cost. Argon2id is deliberately slow;
// this benchmark exists so a configuration change that makes it too slow (or
// dangerously fast) is visible.
func BenchmarkPasswordHash(b *testing.B) {
	hasher := NewPasswordHasher(DefaultArgon2Params())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := hasher.Hash("a representative password"); err != nil {
			b.Fatal(err)
		}
	}
}
