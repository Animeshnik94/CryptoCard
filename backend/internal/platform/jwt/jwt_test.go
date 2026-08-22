package jwt

import (
	"errors"
	"strings"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	testSecret = "a-test-signing-secret-of-at-least-32-bytes"
	testIssuer = "cryptocard-test"
)

func newTestManager(ttl time.Duration) *Manager {
	return NewManager(testSecret, testIssuer, ttl)
}

func TestIssueAndVerify(t *testing.T) {
	manager := newTestManager(15 * time.Minute)
	userID := uuid.New()

	token, expiresAt, err := manager.IssueAccessToken(userID, 2)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}
	if token == "" {
		t.Fatal("IssueAccessToken returned an empty token")
	}
	if !expiresAt.After(time.Now().UTC()) {
		t.Error("the token expires in the past")
	}

	claims, err := manager.Verify(token)
	if err != nil {
		t.Fatalf("Verify rejected a freshly issued token: %v", err)
	}

	gotUserID, err := claims.UserID()
	if err != nil {
		t.Fatalf("UserID failed: %v", err)
	}
	if gotUserID != userID {
		t.Errorf("subject = %s, want %s", gotUserID, userID)
	}
	if claims.KYCLevel != 2 {
		t.Errorf("kyc claim = %d, want 2", claims.KYCLevel)
	}
	if claims.Issuer != testIssuer {
		t.Errorf("issuer = %s, want %s", claims.Issuer, testIssuer)
	}
	if claims.ID == "" {
		t.Error("token has no jti; individual tokens cannot be denylisted")
	}
}

// TestTokensAreUnique checks that every token carries a distinct jti, which is
// what makes a single token revocable after a forced logout.
func TestTokensAreUnique(t *testing.T) {
	manager := newTestManager(15 * time.Minute)
	userID := uuid.New()

	first, _, err := manager.IssueAccessToken(userID, 1)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}
	second, _, err := manager.IssueAccessToken(userID, 1)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}

	firstClaims, err := manager.Verify(first)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	secondClaims, err := manager.Verify(second)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}

	if firstClaims.ID == secondClaims.ID {
		t.Error("two tokens share a jti")
	}
}

// TestVerifyRejectsExpiredToken checks the expiry check.
func TestVerifyRejectsExpiredToken(t *testing.T) {
	// A negative TTL mints a token that is already past its expiry.
	manager := newTestManager(-time.Minute)

	token, _, err := manager.IssueAccessToken(uuid.New(), 1)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}

	_, err = manager.Verify(token)
	if !errors.Is(err, ErrTokenExpired) {
		t.Errorf("Verify returned %v, want ErrTokenExpired", err)
	}
}

// TestVerifyRejectsWrongSecret checks signature validation.
func TestVerifyRejectsWrongSecret(t *testing.T) {
	issuer := newTestManager(15 * time.Minute)
	attacker := NewManager("a-completely-different-secret-value-32b", testIssuer, 15*time.Minute)

	token, _, err := issuer.IssueAccessToken(uuid.New(), 1)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}

	if _, err := attacker.Verify(token); err == nil {
		t.Error("a token verified against the wrong secret")
	}
}

// TestVerifyRejectsAlgNone is the classic JWT forgery: an attacker rewrites the
// header to "alg": "none", strips the signature, and the token is accepted if
// the signing method is not pinned. This must always fail.
func TestVerifyRejectsAlgNone(t *testing.T) {
	manager := newTestManager(15 * time.Minute)
	userID := uuid.New()
	now := time.Now().UTC()

	forged := gojwt.NewWithClaims(gojwt.SigningMethodNone, Claims{
		RegisteredClaims: gojwt.RegisteredClaims{
			Subject:   userID.String(),
			Issuer:    testIssuer,
			Audience:  gojwt.ClaimStrings{testIssuer},
			ID:        uuid.NewString(),
			IssuedAt:  gojwt.NewNumericDate(now),
			NotBefore: gojwt.NewNumericDate(now),
			ExpiresAt: gojwt.NewNumericDate(now.Add(time.Hour)),
		},
		TokenType: tokenTypeAccess,
		KYCLevel:  3,
	})

	unsigned, err := forged.SignedString(gojwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("could not build the forged token: %v", err)
	}

	if _, err := manager.Verify(unsigned); err == nil {
		t.Fatal("a token signed with alg=none was accepted; the signing method is not pinned")
	}
}

// TestVerifyRejectsWrongIssuerOrAudience checks that a token minted for another
// service cannot be replayed here.
func TestVerifyRejectsWrongIssuerOrAudience(t *testing.T) {
	foreign := NewManager(testSecret, "some-other-service", 15*time.Minute)
	local := newTestManager(15 * time.Minute)

	token, _, err := foreign.IssueAccessToken(uuid.New(), 1)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}

	if _, err := local.Verify(token); err == nil {
		t.Error("a token from a different issuer was accepted")
	}
}

// TestVerifyRejectsMalformedToken checks that garbage input fails cleanly.
func TestVerifyRejectsMalformedToken(t *testing.T) {
	manager := newTestManager(15 * time.Minute)

	for _, token := range []string{
		"",
		"not-a-token",
		"a.b.c",
		"eyJhbGciOiJIUzI1NiJ9",
		strings.Repeat("x", 500),
	} {
		if _, err := manager.Verify(token); err == nil {
			t.Errorf("Verify accepted malformed input %q", token)
		}
	}
}

// TestVerifyRejectsWrongTokenType checks the purpose tag, which stops a token
// minted for one use from being replayed for another.
func TestVerifyRejectsWrongTokenType(t *testing.T) {
	manager := newTestManager(15 * time.Minute)
	now := time.Now().UTC()

	mislabelled := gojwt.NewWithClaims(gojwt.SigningMethodHS256, Claims{
		RegisteredClaims: gojwt.RegisteredClaims{
			Subject:   uuid.NewString(),
			Issuer:    testIssuer,
			Audience:  gojwt.ClaimStrings{testIssuer},
			ID:        uuid.NewString(),
			IssuedAt:  gojwt.NewNumericDate(now),
			NotBefore: gojwt.NewNumericDate(now),
			ExpiresAt: gojwt.NewNumericDate(now.Add(time.Hour)),
		},
		TokenType: "refresh",
		KYCLevel:  1,
	})

	signed, err := mislabelled.SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("could not sign the test token: %v", err)
	}

	if _, err := manager.Verify(signed); !errors.Is(err, ErrWrongTokenType) {
		t.Errorf("Verify returned %v, want ErrWrongTokenType", err)
	}
}

// TestVerifyRejectsNonUUIDSubject checks that a token whose subject cannot name
// a user is refused rather than propagating a nil user id.
func TestVerifyRejectsNonUUIDSubject(t *testing.T) {
	manager := newTestManager(15 * time.Minute)
	now := time.Now().UTC()

	token := gojwt.NewWithClaims(gojwt.SigningMethodHS256, Claims{
		RegisteredClaims: gojwt.RegisteredClaims{
			Subject:   "admin",
			Issuer:    testIssuer,
			Audience:  gojwt.ClaimStrings{testIssuer},
			ID:        uuid.NewString(),
			IssuedAt:  gojwt.NewNumericDate(now),
			NotBefore: gojwt.NewNumericDate(now),
			ExpiresAt: gojwt.NewNumericDate(now.Add(time.Hour)),
		},
		TokenType: tokenTypeAccess,
	})

	signed, err := token.SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("could not sign the test token: %v", err)
	}

	if _, err := manager.Verify(signed); err == nil {
		t.Error("a token with a non-uuid subject was accepted")
	}
}
