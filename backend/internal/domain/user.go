package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// UserStatus is the lifecycle state of an account.
type UserStatus string

const (
	UserStatusPendingVerification UserStatus = "pending_verification"
	UserStatusActive              UserStatus = "active"
	UserStatusSuspended           UserStatus = "suspended"
	UserStatusClosed              UserStatus = "closed"
)

// KYC tiers. Each tier unlocks higher limits and more capabilities.
const (
	KYCLevelNone     = 0 // email only: may hold a balance, may not spend
	KYCLevelBasic    = 1 // name, date of birth, country: virtual card, low limits
	KYCLevelVerified = 2 // government ID: full limits
	KYCLevelEnhanced = 3 // proof of address and source of funds: highest limits
)

// OAuthProvider names a federated identity provider.
type OAuthProvider string

const (
	OAuthProviderApple  OAuthProvider = "apple"
	OAuthProviderGoogle OAuthProvider = "google"
)

// maxFailedLogins is how many consecutive wrong passwords lock an account.
const maxFailedLogins = 5

// loginLockDuration is how long an account stays locked after too many
// failures. Long enough to make online guessing pointless, short enough that a
// legitimate user is not locked out for the day.
const loginLockDuration = 15 * time.Minute

// User is an account holder.
//
// The password hash is present only for accounts created with an email and
// password; a user who only ever signed in with Apple or Google has none.
type User struct {
	ID               uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	Email            string     `gorm:"type:citext;not null"`
	PasswordHash     *string    `gorm:"type:text"`
	Phone            *string    `gorm:"type:text"`
	Status           UserStatus `gorm:"type:text;not null;default:pending_verification"`
	KYCLevel         int        `gorm:"column:kyc_level;type:smallint;not null;default:0"`
	EmailVerifiedAt  *time.Time
	LastLoginAt      *time.Time
	FailedLoginCount int `gorm:"type:smallint;not null;default:0"`
	LockedUntil      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time `gorm:"index"`

	// Profile is loaded on demand; it is not required to authenticate.
	Profile *UserProfile `gorm:"foreignKey:UserID"`
}

// TableName pins the table so a GORM naming change cannot silently repoint it.
func (User) TableName() string { return "users" }

// IsActive reports whether the account may use the API.
func (u *User) IsActive() bool {
	return u.Status == UserStatusActive && u.DeletedAt == nil
}

// IsLocked reports whether the account is currently locked out after repeated
// failed logins.
func (u *User) IsLocked(now time.Time) bool {
	return u.LockedUntil != nil && u.LockedUntil.After(now)
}

// HasPassword reports whether the account can authenticate with a password.
// Federated-only accounts cannot, and must not be told that the password is
// merely wrong.
func (u *User) HasPassword() bool {
	return u.PasswordHash != nil && *u.PasswordHash != ""
}

// EmailVerified reports whether the email address has been confirmed.
func (u *User) EmailVerified() bool { return u.EmailVerifiedAt != nil }

// RegisterFailedLogin increments the failure counter and locks the account
// once the threshold is crossed. Returns true when the account became locked.
func (u *User) RegisterFailedLogin(now time.Time) bool {
	u.FailedLoginCount++
	if u.FailedLoginCount < maxFailedLogins {
		return false
	}
	until := now.Add(loginLockDuration)
	u.LockedUntil = &until
	u.FailedLoginCount = 0
	return true
}

// RegisterSuccessfulLogin clears the failure state and records the login time.
func (u *User) RegisterSuccessfulLogin(now time.Time) {
	u.FailedLoginCount = 0
	u.LockedUntil = nil
	u.LastLoginAt = &now
}

// CanSpend reports whether the account's KYC tier permits card spending.
func (u *User) CanSpend() bool {
	return u.IsActive() && u.KYCLevel >= KYCLevelBasic
}

// NormaliseEmail lower-cases and trims an email for storage and lookup.
//
// The column is citext so comparison is already case-insensitive; normalising
// on the way in keeps what is displayed back to the user predictable too.
func NormaliseEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// UserProfile holds the personal details attached to an account.
type UserProfile struct {
	UserID          uuid.UUID `gorm:"type:uuid;primaryKey"`
	FirstName       *string
	LastName        *string
	DateOfBirth     *time.Time `gorm:"type:date"`
	CountryCode     *string    `gorm:"type:char(2)"`
	AvatarURL       *string
	DisplayCurrency AssetCode `gorm:"type:char(3);not null;default:EUR"`
	Locale          string    `gorm:"type:text;not null;default:en"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// TableName pins the table name.
func (UserProfile) TableName() string { return "user_profiles" }

// FullName renders the display name, falling back to an empty string when the
// profile is incomplete.
func (p *UserProfile) FullName() string {
	if p == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if p.FirstName != nil && *p.FirstName != "" {
		parts = append(parts, *p.FirstName)
	}
	if p.LastName != nil && *p.LastName != "" {
		parts = append(parts, *p.LastName)
	}
	return strings.Join(parts, " ")
}

// OAuthIdentity links a federated login to a local account.
type OAuthIdentity struct {
	ID          uuid.UUID     `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID      uuid.UUID     `gorm:"type:uuid;not null"`
	Provider    OAuthProvider `gorm:"type:text;not null"`
	ProviderUID string        `gorm:"type:text;not null"`
	Email       *string       `gorm:"type:citext"`
	CreatedAt   time.Time
}

// TableName pins the table name.
func (OAuthIdentity) TableName() string { return "oauth_identities" }

// RefreshToken is one issued refresh token.
//
// Tokens form a family: each rotation links to its parent. Presenting a token
// that has already been rotated means it was captured, so the whole family is
// revoked at once rather than just that token.
type RefreshToken struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID    uuid.UUID  `gorm:"type:uuid;not null"`
	TokenHash []byte     `gorm:"type:bytea;not null"`
	ParentID  *uuid.UUID `gorm:"type:uuid"`
	FamilyID  uuid.UUID  `gorm:"type:uuid;not null"`
	UserAgent *string
	IPAddress *IPAddress `gorm:"type:inet"`
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

// TableName pins the table name.
func (RefreshToken) TableName() string { return "refresh_tokens" }

// IsUsable reports whether the token may still be exchanged.
func (t *RefreshToken) IsUsable(now time.Time) bool {
	return t.RevokedAt == nil && t.ExpiresAt.After(now)
}

// IsRevoked reports whether the token has been explicitly revoked.
func (t *RefreshToken) IsRevoked() bool { return t.RevokedAt != nil }

// IsExpired reports whether the token has passed its expiry.
func (t *RefreshToken) IsExpired(now time.Time) bool {
	return !t.ExpiresAt.After(now)
}
