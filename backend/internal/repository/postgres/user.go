package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/cryptocard/backend/internal/domain"
)

// userRepository persists accounts, profiles and federated identities.
type userRepository struct {
	base
}

// Create inserts a new account.
func (r *userRepository) Create(ctx context.Context, tx *gorm.DB, user *domain.User) error {
	user.Email = domain.NormaliseEmail(user.Email)

	if err := r.conn(ctx, tx).Create(user).Error; err != nil {
		return translate(err, "user: create")
	}
	return nil
}

// Update writes the mutable columns of an account.
//
// The column list is explicit rather than a blanket Save: an accidental
// zero-valued struct must never be able to clear a password hash or reset a
// KYC level.
func (r *userRepository) Update(ctx context.Context, tx *gorm.DB, user *domain.User) error {
	result := r.conn(ctx, tx).
		Model(&domain.User{}).
		Where("id = ? AND deleted_at IS NULL", user.ID).
		Select("password_hash", "phone", "status", "kyc_level", "email_verified_at",
			"last_login_at", "failed_login_count", "locked_until").
		Updates(user)

	if result.Error != nil {
		return translate(result.Error, "user: update")
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound.WithMessage("Account not found.")
	}
	return nil
}

// FindByID returns a live account.
func (r *userRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	var user domain.User

	err := r.conn(ctx, nil).
		Where("id = ? AND deleted_at IS NULL", id).
		Take(&user).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Account not found.").WithCause(err)
		}
		return nil, translate(err, "user: find by id")
	}

	return &user, nil
}

// FindByEmail resolves an account by address.
//
// The column is citext, so the comparison is case-insensitive in the database
// and no LOWER() wrapper is needed — which also keeps the index usable.
func (r *userRepository) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	var user domain.User

	err := r.conn(ctx, nil).
		Where("email = ? AND deleted_at IS NULL", domain.NormaliseEmail(email)).
		Take(&user).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Account not found.").WithCause(err)
		}
		return nil, translate(err, "user: find by email")
	}

	return &user, nil
}

// EmailExists reports whether a live account already holds this address.
func (r *userRepository) EmailExists(ctx context.Context, email string) (bool, error) {
	var count int64

	err := r.conn(ctx, nil).
		Model(&domain.User{}).
		Where("email = ? AND deleted_at IS NULL", domain.NormaliseEmail(email)).
		Count(&count).Error
	if err != nil {
		return false, translate(err, "user: email exists")
	}

	return count > 0, nil
}

// FindByOAuth resolves a federated login to the local account.
func (r *userRepository) FindByOAuth(ctx context.Context, provider domain.OAuthProvider, providerUID string) (*domain.User, error) {
	var user domain.User

	err := r.conn(ctx, nil).
		Joins("JOIN oauth_identities oi ON oi.user_id = users.id").
		Where("oi.provider = ? AND oi.provider_uid = ? AND users.deleted_at IS NULL", provider, providerUID).
		Take(&user).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("No account is linked to this login.").WithCause(err)
		}
		return nil, translate(err, "user: find by oauth")
	}

	return &user, nil
}

// LinkOAuth attaches a federated identity to an account.
//
// Re-linking an identity that is already attached is a no-op rather than an
// error: signing in twice with the same Apple ID is normal.
func (r *userRepository) LinkOAuth(ctx context.Context, tx *gorm.DB, identity *domain.OAuthIdentity) error {
	err := r.conn(ctx, tx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "provider"}, {Name: "provider_uid"}},
			DoNothing: true,
		}).
		Create(identity).Error
	if err != nil {
		return translate(err, "user: link oauth")
	}
	return nil
}

// CreateProfile inserts the personal details for an account.
func (r *userRepository) CreateProfile(ctx context.Context, tx *gorm.DB, profile *domain.UserProfile) error {
	if err := r.conn(ctx, tx).Create(profile).Error; err != nil {
		return translate(err, "user: create profile")
	}
	return nil
}

// UpdateProfile writes the mutable profile columns.
func (r *userRepository) UpdateProfile(ctx context.Context, tx *gorm.DB, profile *domain.UserProfile) error {
	result := r.conn(ctx, tx).
		Model(&domain.UserProfile{}).
		Where("user_id = ?", profile.UserID).
		Select("first_name", "last_name", "date_of_birth", "country_code",
			"avatar_url", "display_currency", "locale").
		Updates(profile)

	if result.Error != nil {
		return translate(result.Error, "user: update profile")
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound.WithMessage("Profile not found.")
	}
	return nil
}

// FindProfile returns the personal details for an account.
func (r *userRepository) FindProfile(ctx context.Context, userID uuid.UUID) (*domain.UserProfile, error) {
	var profile domain.UserProfile

	err := r.conn(ctx, nil).Where("user_id = ?", userID).Take(&profile).Error
	if err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrNotFound.WithMessage("Profile not found.").WithCause(err)
		}
		return nil, translate(err, "user: find profile")
	}

	return &profile, nil
}

// ---------------------------------------------------------------------------
// Refresh tokens
// ---------------------------------------------------------------------------

// refreshTokenRepository persists the refresh token rotation chain.
type refreshTokenRepository struct {
	base
}

// Create stores a newly issued token.
func (r *refreshTokenRepository) Create(ctx context.Context, tx *gorm.DB, token *domain.RefreshToken) error {
	if err := r.conn(ctx, tx).Create(token).Error; err != nil {
		return translate(err, "refresh token: create")
	}
	return nil
}

// FindByHash resolves a token by its peppered digest.
//
// Revoked and expired tokens are returned rather than filtered out: the
// service needs to see a revoked token to recognise reuse, which is the signal
// that a token was stolen.
func (r *refreshTokenRepository) FindByHash(ctx context.Context, hash []byte) (*domain.RefreshToken, error) {
	var token domain.RefreshToken

	if err := r.conn(ctx, nil).Where("token_hash = ?", hash).Take(&token).Error; err != nil {
		if pgNoRows(err) {
			return nil, domain.ErrTokenInvalid.WithCause(err)
		}
		return nil, translate(err, "refresh token: find by hash")
	}

	return &token, nil
}

// Revoke marks a single token as no longer usable.
func (r *refreshTokenRepository) Revoke(ctx context.Context, tx *gorm.DB, id uuid.UUID, at time.Time) error {
	err := r.conn(ctx, tx).
		Model(&domain.RefreshToken{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", at).Error
	if err != nil {
		return translate(err, "refresh token: revoke")
	}
	return nil
}

// RevokeFamily kills every token descended from one login.
//
// Called when a token that was already rotated is presented again. The honest
// client and the attacker both hold tokens from this family and there is no way
// to tell which is which, so the safe move is to end the session entirely and
// make the user sign in again.
func (r *refreshTokenRepository) RevokeFamily(ctx context.Context, tx *gorm.DB, familyID uuid.UUID, at time.Time) error {
	err := r.conn(ctx, tx).
		Model(&domain.RefreshToken{}).
		Where("family_id = ? AND revoked_at IS NULL", familyID).
		Update("revoked_at", at).Error
	if err != nil {
		return translate(err, "refresh token: revoke family")
	}
	return nil
}

// RevokeAllForUser signs an account out of every device.
func (r *refreshTokenRepository) RevokeAllForUser(ctx context.Context, tx *gorm.DB, userID uuid.UUID, at time.Time) error {
	err := r.conn(ctx, tx).
		Model(&domain.RefreshToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", at).Error
	if err != nil {
		return translate(err, "refresh token: revoke all")
	}
	return nil
}

// DeleteExpired prunes tokens past their expiry.
func (r *refreshTokenRepository) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	result := r.conn(ctx, nil).
		Where("expires_at < ?", before).
		Delete(&domain.RefreshToken{})

	if result.Error != nil {
		return 0, translate(result.Error, "refresh token: delete expired")
	}

	return result.RowsAffected, nil
}
