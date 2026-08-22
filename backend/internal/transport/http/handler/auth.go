package handler

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// AuthHandler serves registration and session endpoints.
//
// Sign in with Apple and Google are deliberately not exposed. Verifying a
// provider ID token properly means fetching and caching that provider's JWKS,
// handling key rotation, and for Apple signing a client secret with ES256 —
// and none of it can be exercised without a paid Apple Developer account and a
// Google Cloud project. Rather than ship endpoints that answer "not
// configured", the routes are absent.
//
// The service layer and the `oauth_identities` table still model federated
// logins, so adding a real verifier later is a change to this file and the
// router, not to the schema or the business logic.
type AuthHandler struct {
	base
	auth *service.AuthService
}

// NewAuthHandler builds the auth handler.
func NewAuthHandler(auth *service.AuthService, val *validator.Validator) *AuthHandler {
	return &AuthHandler{
		base: base{validator: val},
		auth: auth,
	}
}

// Register handles POST /v1/auth/register.
func (h *AuthHandler) Register(c *fiber.Ctx) error {
	var request dto.RegisterRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	result, err := h.auth.Register(c.UserContext(), service.RegisterInput{
		Email:     request.Email,
		Password:  request.Password,
		FirstName: request.FirstName,
		LastName:  request.LastName,
		Country:   request.Country,
	}, requestContext(c))
	if err != nil {
		return err
	}

	return created(c, authResponse(result))
}

// Login handles POST /v1/auth/login.
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	var request dto.LoginRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	result, err := h.auth.Login(c.UserContext(), request.Email, request.Password, requestContext(c))
	if err != nil {
		return err
	}

	return ok(c, authResponse(result))
}

// Refresh handles POST /v1/auth/refresh.
func (h *AuthHandler) Refresh(c *fiber.Ctx) error {
	var request dto.RefreshRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	result, err := h.auth.Refresh(c.UserContext(), request.RefreshToken, requestContext(c))
	if err != nil {
		return err
	}

	return ok(c, authResponse(result))
}

// Logout handles POST /v1/auth/logout.
func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	var request dto.LogoutRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	if request.AllDevices {
		userID, err := middleware.UserID(c)
		if err != nil {
			return err
		}
		if err := h.auth.LogoutEverywhere(c.UserContext(), userID, requestContext(c)); err != nil {
			return err
		}
		return noContent(c)
	}

	if err := h.auth.Logout(c.UserContext(), request.RefreshToken, requestContext(c)); err != nil {
		return err
	}

	return noContent(c)
}

// authResponse maps a service result onto the wire format.
func authResponse(result *service.AuthResult) dto.AuthResponse {
	return dto.AuthResponse{
		User: dto.NewUser(result.User),
		Tokens: dto.TokenResponse{
			AccessToken:      result.Tokens.AccessToken,
			RefreshToken:     result.Tokens.RefreshToken,
			TokenType:        result.Tokens.TokenType,
			AccessExpiresAt:  result.Tokens.AccessExpiresAt,
			RefreshExpiresAt: result.Tokens.RefreshExpiresAt,
			ExpiresIn:        int(time.Until(result.Tokens.AccessExpiresAt).Seconds()),
		},
	}
}
