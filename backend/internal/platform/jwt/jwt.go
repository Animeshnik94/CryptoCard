// Package jwt issues and verifies the short-lived access tokens used to
// authenticate API requests.
//
// Only access tokens are JWTs. Refresh tokens are opaque random values stored
// hashed in the database (see platform/crypto), because a refresh token must
// be revocable the moment it is stolen.
package jwt

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Errors returned by verification.
var (
	ErrTokenExpired   = errors.New("jwt: token has expired")
	ErrTokenMalformed = errors.New("jwt: token is malformed")
	ErrTokenInvalid   = errors.New("jwt: token signature or claims are invalid")
	ErrWrongTokenType = errors.New("jwt: token is not an access token")
)

// tokenTypeAccess tags the token purpose inside the claims.
//
// Without this tag, a token minted for one purpose could be replayed for
// another. The type is verified on every request.
const tokenTypeAccess = "access"

// Claims is the payload of an access token.
type Claims struct {
	jwt.RegisteredClaims

	// TokenType pins the token to its purpose.
	TokenType string `json:"typ"`
	// KYCLevel lets middleware reject an under-verified user without a
	// database round trip on every request.
	KYCLevel int `json:"kyc"`
}

// UserID parses the subject claim into a UUID.
func (c *Claims) UserID() (uuid.UUID, error) {
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		return uuid.Nil, fmt.Errorf("jwt: subject is not a uuid: %w", err)
	}
	return id, nil
}

// Manager mints and verifies access tokens.
type Manager struct {
	secret    []byte
	issuer    string
	accessTTL time.Duration
}

// NewManager builds a token manager.
func NewManager(secret, issuer string, accessTTL time.Duration) *Manager {
	return &Manager{
		secret:    []byte(secret),
		issuer:    issuer,
		accessTTL: accessTTL,
	}
}

// AccessTTL exposes the configured lifetime so handlers can report expires_in
// without duplicating the value.
func (m *Manager) AccessTTL() time.Duration { return m.accessTTL }

// IssueAccessToken mints a signed access token for a user.
//
// Every token carries a unique jti, which makes individual tokens
// denylistable after a forced logout without waiting for expiry.
func (m *Manager) IssueAccessToken(userID uuid.UUID, kycLevel int) (string, time.Time, error) {
	now := time.Now().UTC()
	expiresAt := now.Add(m.accessTTL)

	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			Issuer:    m.issuer,
			Audience:  jwt.ClaimStrings{m.issuer},
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
		TokenType: tokenTypeAccess,
		KYCLevel:  kycLevel,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("jwt: sign token: %w", err)
	}

	return signed, expiresAt, nil
}

// Verify parses and validates an access token, returning its claims.
//
// The signing method is pinned to HS256. Without that check, a token with
// "alg": "none" — or one signed with the public half of an RSA key — would be
// accepted, which is the classic JWT forgery.
func (m *Manager) Verify(tokenString string) (*Claims, error) {
	claims := &Claims{}

	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithAudience(m.issuer),
		jwt.WithExpirationRequired(),
		// No leeway: clocks in a container fleet are NTP-synced, and slack
		// here only extends the life of a compromised token.
		jwt.WithLeeway(0),
	)

	_, err := parser.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (any, error) {
		return m.secret, nil
	})
	if err != nil {
		switch {
		case errors.Is(err, jwt.ErrTokenExpired):
			return nil, ErrTokenExpired
		case errors.Is(err, jwt.ErrTokenMalformed):
			return nil, ErrTokenMalformed
		default:
			return nil, fmt.Errorf("%w: %v", ErrTokenInvalid, err)
		}
	}

	if claims.TokenType != tokenTypeAccess {
		return nil, ErrWrongTokenType
	}
	if _, err := claims.UserID(); err != nil {
		return nil, ErrTokenInvalid
	}

	return claims, nil
}
