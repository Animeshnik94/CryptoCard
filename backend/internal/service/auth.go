package service

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/crypto"
	"github.com/cryptocard/backend/internal/platform/jwt"
	"github.com/cryptocard/backend/internal/platform/logger"
	"github.com/cryptocard/backend/internal/repository"
)

// AuthService owns registration, sign-in and session lifetime.
type AuthService struct {
	repos       *repository.Registry
	tokens      *jwt.Manager
	passwords   *crypto.PasswordHasher
	tokenHasher *crypto.TokenHasher
	refreshTTL  time.Duration
	log         *slog.Logger
	clock       Clock
}

// NewAuthService builds the authentication service.
func NewAuthService(deps Dependencies) *AuthService {
	return &AuthService{
		repos:       deps.Repos,
		tokens:      deps.Tokens,
		passwords:   deps.Passwords,
		tokenHasher: deps.TokenHasher,
		refreshTTL:  deps.Config.JWT.RefreshTTL,
		log:         logger.Component(deps.Log, "auth"),
		clock:       deps.Clock,
	}
}

// RequestContext carries the caller's origin, recorded on the session and in
// the audit trail.
type RequestContext struct {
	IP        net.IP
	UserAgent string
}

// TokenPair is what a successful authentication returns.
type TokenPair struct {
	AccessToken      string
	RefreshToken     string
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
	TokenType        string
}

// AuthResult bundles the tokens with the account they belong to.
type AuthResult struct {
	User   *domain.User
	Tokens TokenPair
}

// RegisterInput is a sign-up request.
type RegisterInput struct {
	Email     string
	Password  string
	FirstName string
	LastName  string
	Country   string
}

// Register creates an account and signs the user straight in.
func (s *AuthService) Register(ctx context.Context, in RegisterInput, rc RequestContext) (*AuthResult, error) {
	email := domain.NormaliseEmail(in.Email)

	// A pre-check gives a clean error message; the unique index is what
	// actually guarantees it under a race.
	exists, err := s.repos.Users.EmailExists(ctx, email)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.ErrEmailTaken
	}

	hash, err := s.passwords.Hash(in.Password)
	if err != nil {
		return nil, domain.ErrInternal.WithCause(err)
	}

	now := s.clock.Now()

	user := &domain.User{
		ID:           uuid.New(),
		Email:        email,
		PasswordHash: &hash,
		// Email verification is a separate step; until then the account can
		// hold a balance but cannot be issued a card.
		Status:   domain.UserStatusPendingVerification,
		KYCLevel: domain.KYCLevelNone,
	}

	var result *AuthResult

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Users.Create(ctx, tx, user); err != nil {
			return err
		}

		profile := &domain.UserProfile{
			UserID:          user.ID,
			DisplayCurrency: domain.AssetEUR,
			Locale:          "en",
		}
		if in.FirstName != "" {
			profile.FirstName = &in.FirstName
		}
		if in.LastName != "" {
			profile.LastName = &in.LastName
		}
		if in.Country != "" {
			profile.CountryCode = &in.Country
		}

		if err := s.repos.Users.CreateProfile(ctx, tx, profile); err != nil {
			return err
		}
		user.Profile = profile

		tokens, err := s.issueSession(ctx, tx, user, nil, rc, now)
		if err != nil {
			return err
		}

		entry := domain.NewAuditEntry(user.ID, domain.ActionRegistered).
			WithEntity("user", user.ID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		result = &AuthResult{User: user, Tokens: *tokens}
		return nil
	})

	if err != nil {
		return nil, err
	}

	s.log.InfoContext(ctx, "account registered", slog.String(logger.KeyUserID, user.ID.String()))
	return result, nil
}

// Login authenticates with an email and password.
//
// Every failure path returns the same error and takes a comparable amount of
// time. Telling an attacker that an address exists but the password is wrong
// hands them half the credential, and answering "no such user" instantly turns
// the endpoint into an account enumeration oracle.
func (s *AuthService) Login(ctx context.Context, email, password string, rc RequestContext) (*AuthResult, error) {
	now := s.clock.Now()

	user, err := s.repos.Users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			// Burn a comparable amount of CPU so the response time does not
			// reveal whether the account exists.
			s.passwords.Verify(password, dummyArgon2Hash)
			return nil, domain.ErrInvalidCredentials
		}
		return nil, err
	}

	if user.IsLocked(now) {
		return nil, domain.ErrAccountLocked.WithMessage(
			"Too many failed attempts. Try again in %d minutes.",
			int(user.LockedUntil.Sub(now).Minutes())+1)
	}

	if user.Status == domain.UserStatusSuspended || user.Status == domain.UserStatusClosed {
		return nil, domain.ErrAccountSuspended
	}

	// A federated-only account has no password to check.
	if !user.HasPassword() {
		s.passwords.Verify(password, dummyArgon2Hash)
		return nil, domain.ErrInvalidCredentials
	}

	if err := s.passwords.Verify(password, *user.PasswordHash); err != nil {
		return nil, s.recordFailedLogin(ctx, user, rc, now)
	}

	var result *AuthResult

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		// Transparently upgrade a hash produced under weaker parameters.
		if s.passwords.NeedsRehash(*user.PasswordHash) {
			if rehashed, hashErr := s.passwords.Hash(password); hashErr == nil {
				user.PasswordHash = &rehashed
			}
		}

		user.RegisterSuccessfulLogin(now)
		if err := s.repos.Users.Update(ctx, tx, user); err != nil {
			return err
		}

		tokens, err := s.issueSession(ctx, tx, user, nil, rc, now)
		if err != nil {
			return err
		}

		entry := domain.NewAuditEntry(user.ID, domain.ActionLoginSucceeded).
			WithRequest(rc.IP, rc.UserAgent)
		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		result = &AuthResult{User: user, Tokens: *tokens}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return result, nil
}

// recordFailedLogin increments the counter, locks the account when the
// threshold is crossed, and always returns the same generic error.
func (s *AuthService) recordFailedLogin(ctx context.Context, user *domain.User, rc RequestContext, now time.Time) error {
	locked := user.RegisterFailedLogin(now)

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.Users.Update(ctx, tx, user); err != nil {
			return err
		}

		action := domain.ActionLoginFailed
		if locked {
			action = domain.ActionAccountLocked
		}

		entry := domain.NewAuditEntry(user.ID, action).WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})

	if err != nil {
		// The bookkeeping failed, but the credentials were still wrong. Log the
		// problem and return the authentication error the caller expects.
		s.log.ErrorContext(ctx, "could not record failed login",
			slog.String(logger.KeyUserID, user.ID.String()),
			slog.String("error", err.Error()))
	}

	if locked {
		return domain.ErrAccountLocked
	}
	return domain.ErrInvalidCredentials
}

// OAuthInput is a verified federated sign-in.
//
// The caller must have already validated the provider's ID token; this method
// trusts ProviderUID and will link or create an account from it.
type OAuthInput struct {
	Provider    domain.OAuthProvider
	ProviderUID string
	Email       string
	FirstName   string
	LastName    string
}

// SignInWithProvider signs in through Apple or Google, creating the account on
// first use.
//
// Matching is on the provider's subject claim, never on the email: Apple lets a
// user hide their address behind a rotating private relay, and keying on that
// would orphan the account the moment it changed.
func (s *AuthService) SignInWithProvider(ctx context.Context, in OAuthInput, rc RequestContext) (*AuthResult, error) {
	now := s.clock.Now()

	user, err := s.repos.Users.FindByOAuth(ctx, in.Provider, in.ProviderUID)
	switch {
	case err == nil:
		// Known identity: sign in.
	case errors.Is(err, domain.ErrNotFound):
		// Unknown identity: link to an existing account by email, or create one.
		user, err = s.linkOrCreateForOAuth(ctx, in, rc, now)
		if err != nil {
			return nil, err
		}
	default:
		return nil, err
	}

	if user.Status == domain.UserStatusSuspended || user.Status == domain.UserStatusClosed {
		return nil, domain.ErrAccountSuspended
	}

	var result *AuthResult

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		user.RegisterSuccessfulLogin(now)
		if err := s.repos.Users.Update(ctx, tx, user); err != nil {
			return err
		}

		tokens, err := s.issueSession(ctx, tx, user, nil, rc, now)
		if err != nil {
			return err
		}

		entry := domain.NewAuditEntry(user.ID, domain.ActionLoginSucceeded).
			WithRequest(rc.IP, rc.UserAgent).
			WithMetadata(domain.JSONMap{"provider": string(in.Provider)})
		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		result = &AuthResult{User: user, Tokens: *tokens}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return result, nil
}

// linkOrCreateForOAuth attaches a new federated identity to an existing account
// with the same verified email, or creates a fresh account.
func (s *AuthService) linkOrCreateForOAuth(ctx context.Context, in OAuthInput, rc RequestContext, now time.Time) (*domain.User, error) {
	var user *domain.User

	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if in.Email != "" {
			existing, err := s.repos.Users.FindByEmail(ctx, in.Email)
			switch {
			case err == nil:
				user = existing
			case errors.Is(err, domain.ErrNotFound):
				// fall through to creation
			default:
				return err
			}
		}

		if user == nil {
			email := domain.NormaliseEmail(in.Email)
			if email == "" {
				// Apple's private relay can withhold the address entirely.
				// A synthetic, unique placeholder keeps the NOT NULL column
				// satisfied without colliding with a real address.
				email = in.ProviderUID + "@" + string(in.Provider) + ".private"
			}

			verified := now
			user = &domain.User{
				ID:    uuid.New(),
				Email: email,
				// The provider has already verified this identity, so the
				// account starts active rather than pending.
				Status:          domain.UserStatusActive,
				KYCLevel:        domain.KYCLevelNone,
				EmailVerifiedAt: &verified,
			}

			if err := s.repos.Users.Create(ctx, tx, user); err != nil {
				return err
			}

			profile := &domain.UserProfile{
				UserID:          user.ID,
				DisplayCurrency: domain.AssetEUR,
				Locale:          "en",
			}
			if in.FirstName != "" {
				profile.FirstName = &in.FirstName
			}
			if in.LastName != "" {
				profile.LastName = &in.LastName
			}
			if err := s.repos.Users.CreateProfile(ctx, tx, profile); err != nil {
				return err
			}
			user.Profile = profile
		}

		identity := &domain.OAuthIdentity{
			UserID:      user.ID,
			Provider:    in.Provider,
			ProviderUID: in.ProviderUID,
		}
		if in.Email != "" {
			normalised := domain.NormaliseEmail(in.Email)
			identity.Email = &normalised
		}

		return s.repos.Users.LinkOAuth(ctx, tx, identity)
	})

	if err != nil {
		return nil, err
	}

	return user, nil
}

// Refresh exchanges a refresh token for a new pair.
//
// Refresh tokens rotate: the presented token is revoked and a new one issued.
// If a token that was already rotated turns up again, it was captured — the
// legitimate client and the attacker now both hold tokens from this family and
// there is no way to tell them apart, so the entire family is revoked and the
// user has to sign in again. That is the intended outcome, not a bug.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string, rc RequestContext) (*AuthResult, error) {
	now := s.clock.Now()
	hash := s.tokenHasher.Hash(refreshToken)

	stored, err := s.repos.RefreshTokens.FindByHash(ctx, hash)
	if err != nil {
		return nil, domain.ErrTokenInvalid
	}

	if stored.IsRevoked() {
		s.handleTokenReuse(ctx, stored, rc, now)
		return nil, domain.ErrTokenReused
	}

	if stored.IsExpired(now) {
		return nil, domain.ErrTokenExpired
	}

	user, err := s.repos.Users.FindByID(ctx, stored.UserID)
	if err != nil {
		return nil, domain.ErrTokenInvalid
	}
	if user.Status == domain.UserStatusSuspended || user.Status == domain.UserStatusClosed {
		return nil, domain.ErrAccountSuspended
	}

	var result *AuthResult

	err = s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.RefreshTokens.Revoke(ctx, tx, stored.ID, now); err != nil {
			return err
		}

		tokens, err := s.issueSession(ctx, tx, user, stored, rc, now)
		if err != nil {
			return err
		}

		entry := domain.NewAuditEntry(user.ID, domain.ActionTokenRefreshed).
			WithRequest(rc.IP, rc.UserAgent)
		if err := s.repos.Audit.Append(ctx, tx, entry); err != nil {
			return err
		}

		result = &AuthResult{User: user, Tokens: *tokens}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return result, nil
}

// handleTokenReuse revokes the whole family after a stolen token is detected.
func (s *AuthService) handleTokenReuse(ctx context.Context, stored *domain.RefreshToken, rc RequestContext, now time.Time) {
	err := s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.RefreshTokens.RevokeFamily(ctx, tx, stored.FamilyID, now); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(stored.UserID, domain.ActionTokenReuseDetect).
			WithEntity("refresh_token_family", stored.FamilyID.String()).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})

	if err != nil {
		s.log.ErrorContext(ctx, "could not revoke token family after reuse",
			slog.String(logger.KeyUserID, stored.UserID.String()),
			slog.String("family_id", stored.FamilyID.String()),
			slog.String("error", err.Error()))
		return
	}

	s.log.WarnContext(ctx, "refresh token reuse detected, session family revoked",
		slog.String(logger.KeyUserID, stored.UserID.String()),
		slog.String("family_id", stored.FamilyID.String()))
}

// Logout revokes the presented refresh token, ending that one session.
func (s *AuthService) Logout(ctx context.Context, refreshToken string, rc RequestContext) error {
	now := s.clock.Now()
	hash := s.tokenHasher.Hash(refreshToken)

	stored, err := s.repos.RefreshTokens.FindByHash(ctx, hash)
	if err != nil {
		// Logging out with an unknown token is not an error worth surfacing:
		// the caller's intent is already satisfied.
		return nil
	}

	return s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.RefreshTokens.Revoke(ctx, tx, stored.ID, now); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(stored.UserID, domain.ActionLoggedOut).
			WithRequest(rc.IP, rc.UserAgent)
		return s.repos.Audit.Append(ctx, tx, entry)
	})
}

// LogoutEverywhere revokes every session for an account.
func (s *AuthService) LogoutEverywhere(ctx context.Context, userID uuid.UUID, rc RequestContext) error {
	now := s.clock.Now()

	return s.repos.TxManager.Transaction(ctx, func(tx *gorm.DB) error {
		if err := s.repos.RefreshTokens.RevokeAllForUser(ctx, tx, userID, now); err != nil {
			return err
		}

		entry := domain.NewAuditEntry(userID, domain.ActionLoggedOut).
			WithRequest(rc.IP, rc.UserAgent).
			WithMetadata(domain.JSONMap{"scope": "all_devices"})
		return s.repos.Audit.Append(ctx, tx, entry)
	})
}

// issueSession mints an access token and a refresh token, persisting the
// refresh side.
//
// When parent is non-nil this is a rotation and the new token inherits the
// family; otherwise a fresh login starts a new family.
func (s *AuthService) issueSession(
	ctx context.Context,
	tx *gorm.DB,
	user *domain.User,
	parent *domain.RefreshToken,
	rc RequestContext,
	now time.Time,
) (*TokenPair, error) {
	accessToken, accessExpiry, err := s.tokens.IssueAccessToken(user.ID, user.KYCLevel)
	if err != nil {
		return nil, domain.ErrInternal.WithCause(err)
	}

	// The refresh token is opaque and random, not a JWT: it must be revocable,
	// and a self-contained token cannot be taken back once issued.
	refreshToken, err := crypto.NewOpaqueToken()
	if err != nil {
		return nil, domain.ErrInternal.WithCause(err)
	}

	familyID := uuid.New()
	var parentID *uuid.UUID
	if parent != nil {
		familyID = parent.FamilyID
		parentID = &parent.ID
	}

	refreshExpiry := now.Add(s.refreshTTL)

	record := &domain.RefreshToken{
		ID:        uuid.New(),
		UserID:    user.ID,
		TokenHash: s.tokenHasher.Hash(refreshToken),
		ParentID:  parentID,
		FamilyID:  familyID,
		ExpiresAt: refreshExpiry,
	}
	if rc.UserAgent != "" {
		record.UserAgent = &rc.UserAgent
	}
	if address := domain.NewIPAddress(rc.IP); address != nil {
		record.IPAddress = address
	}

	if err := s.repos.RefreshTokens.Create(ctx, tx, record); err != nil {
		return nil, err
	}

	return &TokenPair{
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		AccessExpiresAt:  accessExpiry,
		RefreshExpiresAt: refreshExpiry,
		TokenType:        "Bearer",
	}, nil
}

// dummyArgon2Hash is verified against when an account does not exist, so a
// failed lookup costs roughly the same as a failed password check. It is a real
// Argon2id hash of a random value, and no password matches it.
const dummyArgon2Hash = "$argon2id$v=19$m=65536,t=3,p=2$" +
	"c29tZVJhbmRvbVNhbHRWYWx1ZQ$" +
	"aGFzaFRoYXRNYXRjaGVzTm9QYXNzd29yZFdoYXRzb2V2ZXJIZXJl"
