package handler

import (
	"fmt"

	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// CardHandler serves the card management screens.
type CardHandler struct {
	base
	cards *service.CardService
}

// NewCardHandler builds the card handler.
func NewCardHandler(cards *service.CardService, val *validator.Validator) *CardHandler {
	return &CardHandler{
		base:  base{validator: val},
		cards: cards,
	}
}

// Issue handles POST /v1/cards.
//
// The route requires an Idempotency-Key: a retried request must not leave the
// user holding two cards and paying two issuance fees.
func (h *CardHandler) Issue(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	var request dto.IssueCardRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	input := service.IssueCardInput{
		UserID:         userID,
		IsVirtual:      true,
		IdempotencyKey: c.Get("Idempotency-Key"),
	}
	if request.IsVirtual != nil {
		input.IsVirtual = *request.IsVirtual
	}
	if request.SettlementCurrency != "" {
		currency, err := domain.ParseAssetCode(request.SettlementCurrency)
		if err != nil {
			return err
		}
		input.SettlementCurrency = currency
	}

	card, err := h.cards.Issue(c.UserContext(), input, requestContext(c))
	if err != nil {
		return err
	}

	return created(c, dto.NewCard(card))
}

// List handles GET /v1/cards.
func (h *CardHandler) List(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cards, err := h.cards.List(c.UserContext(), userID)
	if err != nil {
		return err
	}

	out := make([]dto.CardResponse, 0, len(cards))
	for i := range cards {
		out = append(out, dto.NewCard(&cards[i]))
	}

	return ok(c, out)
}

// Get handles GET /v1/cards/:id.
//
// The response includes the spend window, so the card screen can show
// "€340 of €1,000 left today" without a second request.
func (h *CardHandler) Get(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	card, err := h.cards.Get(c.UserContext(), userID, cardID)
	if err != nil {
		return err
	}

	response := dto.NewCard(card)

	spent, err := h.cards.SpendWindow(c.UserContext(), cardID)
	if err == nil {
		response.Limits.SpentToday = moneyPtr(spent.Daily)
		response.Limits.SpentThisMonth = moneyPtr(spent.Monthly)

		if limit := card.DailyLimit(); limit != nil {
			remaining := domain.NewMoney(limit.Amount.Sub(spent.Daily.Amount), limit.Asset)
			if remaining.IsNegative() {
				remaining = domain.ZeroMoney(limit.Asset)
			}
			response.Limits.RemainingToday = moneyPtr(remaining)
		}
	}

	return ok(c, response)
}

// RevealDetails handles POST /v1/cards/:id/details.
//
// A POST, not a GET: this has a side effect (an audit entry), and GET responses
// end up in proxy logs, browser history and analytics in ways a card number
// must not.
func (h *CardHandler) RevealDetails(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	details, err := h.cards.RevealDetails(c.UserContext(), userID, cardID, requestContext(c))
	if err != nil {
		return err
	}

	return ok(c, dto.CardDetailsResponse{
		PAN:        details.PAN,
		CVV:        details.CVV,
		Expiry:     fmt.Sprintf("%02d/%02d", details.ExpMonth, details.ExpYear%100),
		Cardholder: details.Cardholder,
		ExpiresAt:  details.ExpiresAt,
	})
}

// Freeze handles POST /v1/cards/:id/freeze.
func (h *CardHandler) Freeze(c *fiber.Ctx) error {
	return h.setFrozen(c, true)
}

// Unfreeze handles POST /v1/cards/:id/unfreeze.
func (h *CardHandler) Unfreeze(c *fiber.Ctx) error {
	return h.setFrozen(c, false)
}

// setFrozen applies a freeze state change.
func (h *CardHandler) setFrozen(c *fiber.Ctx, freeze bool) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	var card *domain.Card
	if freeze {
		card, err = h.cards.Freeze(c.UserContext(), userID, cardID, requestContext(c))
	} else {
		card, err = h.cards.Unfreeze(c.UserContext(), userID, cardID, requestContext(c))
	}
	if err != nil {
		return err
	}

	return ok(c, dto.NewCard(card))
}

// Terminate handles DELETE /v1/cards/:id.
func (h *CardHandler) Terminate(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	if err := h.cards.Terminate(c.UserContext(), userID, cardID, requestContext(c)); err != nil {
		return err
	}

	return noContent(c)
}

// UpdateLimits handles PATCH /v1/cards/:id/limits.
func (h *CardHandler) UpdateLimits(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	var request dto.UpdateLimitsRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	card, err := h.cards.Get(c.UserContext(), userID, cardID)
	if err != nil {
		return err
	}

	// Limits are always expressed in the card's own settlement currency, so the
	// client sends a bare number and cannot accidentally set a euro limit on a
	// dollar card.
	parse := func(raw *string) (*domain.Money, error) {
		if raw == nil {
			return nil, nil
		}
		money, err := domain.ParseMoney(*raw, card.SettlementCurrency)
		if err != nil {
			return nil, err
		}
		return &money, nil
	}

	perTx, err := parse(request.PerTransaction)
	if err != nil {
		return err
	}
	daily, err := parse(request.Daily)
	if err != nil {
		return err
	}
	monthly, err := parse(request.Monthly)
	if err != nil {
		return err
	}

	updated, err := h.cards.UpdateLimits(c.UserContext(), userID, cardID, service.UpdateLimitsInput{
		PerTransaction: perTx,
		Daily:          daily,
		Monthly:        monthly,
	}, requestContext(c))
	if err != nil {
		return err
	}

	return ok(c, dto.NewCard(updated))
}

// ProvisionApplePay handles POST /v1/cards/:id/apple-pay.
func (h *CardHandler) ProvisionApplePay(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	cardID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	var request dto.ApplePayProvisionRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	payload, err := h.cards.ProvisionApplePay(
		c.UserContext(), userID, cardID,
		request.Certificates, request.Nonce, request.NonceSignature)
	if err != nil {
		return err
	}

	return ok(c, fiber.Map{
		"encrypted_pass_data":  payload.EncryptedPassData,
		"activation_data":      payload.ActivationData,
		"ephemeral_public_key": payload.EphemeralPublicKey,
		"wrapped_key":          payload.WrappedKey,
	})
}

// moneyPtr wraps an amount for an optional response field.
func moneyPtr(money domain.Money) *dto.MoneyResponse {
	value := dto.NewMoney(money)
	return &value
}
