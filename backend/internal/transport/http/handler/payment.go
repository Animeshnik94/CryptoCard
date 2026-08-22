package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// PaymentHandler serves quoting and payment execution.
type PaymentHandler struct {
	base
	routing  *service.RoutingService
	payments *service.PaymentService
	clock    service.Clock
}

// NewPaymentHandler builds the payment handler.
func NewPaymentHandler(
	routing *service.RoutingService,
	payments *service.PaymentService,
	clock service.Clock,
	val *validator.Validator,
) *PaymentHandler {
	return &PaymentHandler{
		base:     base{validator: val},
		routing:  routing,
		payments: payments,
		clock:    clock,
	}
}

// Preview handles POST /v1/payments/preview.
//
// Prices a payment without storing anything. The amount screen calls this as
// the user types, so persisting each result would fill the quotes table with
// offers nobody acted on. A preview is explicitly not executable: paying
// requires a real quote from POST /v1/quotes.
func (h *PaymentHandler) Preview(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	request, target, err := h.parseQuoteRequest(c)
	if err != nil {
		return err
	}

	routes, err := h.routing.GetPreview(c.UserContext(), service.QuoteRequest{
		UserID:         userID,
		TargetAmount:   target,
		Kind:           quoteKind(request.Kind),
		PreferredAsset: domain.AssetCode(request.PreferredAsset),
	})
	if err != nil {
		return err
	}

	out := make([]dto.RouteResponse, 0, len(routes))
	for i := range routes {
		out = append(out, routeResponse(&routes[i]))
	}

	return ok(c, out)
}

// CreateQuote handles POST /v1/quotes.
//
// The returned quote is what makes the Pre-Payment Preview trustworthy: it
// freezes the price, the rate and the itemised fees, and executing a payment
// consumes exactly this offer. The countdown in seconds_remaining is not
// cosmetic — once it reaches zero the quote is refused and the app must ask for
// a new one.
func (h *PaymentHandler) CreateQuote(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	request, target, err := h.parseQuoteRequest(c)
	if err != nil {
		return err
	}

	var network domain.Network
	if request.Network != "" {
		network, err = domain.ParseNetwork(request.Network)
		if err != nil {
			return err
		}
	}

	result, err := h.routing.GetQuote(c.UserContext(), service.QuoteRequest{
		UserID:         userID,
		TargetAmount:   target,
		Kind:           quoteKind(request.Kind),
		PreferredAsset: domain.AssetCode(request.PreferredAsset),
		Network:        network,
	})
	if err != nil {
		return err
	}

	return created(c, h.quoteResponse(result))
}

// Execute handles POST /v1/payments.
//
// The route requires an Idempotency-Key. A payment request that times out on a
// flaky mobile connection gets retried by the client, and without the key that
// retry charges the user twice.
func (h *PaymentHandler) Execute(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	var request dto.ExecutePaymentRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	quoteID, err := uuid.Parse(request.QuoteID)
	if err != nil {
		return domain.ErrValidation.WithMessage("quote_id is not a valid identifier.")
	}

	input := service.ExecuteInput{
		UserID:           userID,
		QuoteID:          quoteID,
		MerchantName:     request.MerchantName,
		MerchantCategory: request.MerchantCategory,
		MerchantCountry:  request.MerchantCountry,
		MerchantCity:     request.MerchantCity,
	}

	if request.CardID != "" {
		cardID, err := uuid.Parse(request.CardID)
		if err != nil {
			return domain.ErrValidation.WithMessage("card_id is not a valid identifier.")
		}
		input.CardID = &cardID
	}

	transaction, err := h.payments.Execute(c.UserContext(), input, requestContext(c))
	if err != nil {
		return err
	}

	return created(c, dto.NewTransaction(transaction))
}

// parseQuoteRequest reads and validates a pricing request.
func (h *PaymentHandler) parseQuoteRequest(c *fiber.Ctx) (dto.QuoteRequest, domain.Money, error) {
	var request dto.QuoteRequest
	if err := h.bind(c, &request); err != nil {
		return request, domain.Money{}, err
	}

	asset, err := domain.ParseAssetCode(request.TargetAsset)
	if err != nil {
		return request, domain.Money{}, err
	}

	target, err := domain.ParseMoney(request.TargetAmount, asset)
	if err != nil {
		return request, domain.Money{}, err
	}

	return request, target, nil
}

// quoteKind maps the request field onto the domain kind, defaulting to payment.
func quoteKind(raw string) domain.QuoteKind {
	switch domain.QuoteKind(raw) {
	case domain.QuoteKindConversion:
		return domain.QuoteKindConversion
	case domain.QuoteKindWithdrawal:
		return domain.QuoteKindWithdrawal
	default:
		return domain.QuoteKindPayment
	}
}

// quoteResponse maps a routing result onto the wire format.
func (h *PaymentHandler) quoteResponse(result *service.QuoteResult) dto.QuoteResponse {
	quote := result.Quote
	now := h.clock.Now()

	alternatives := make([]dto.RouteResponse, 0, len(result.Alternatives))
	for i := range result.Alternatives {
		alternatives = append(alternatives, routeResponse(&result.Alternatives[i]))
	}

	selected := routeResponse(&result.Selected)

	return dto.QuoteResponse{
		ID:               quote.ID.String(),
		Kind:             string(quote.Kind),
		SourceAmount:     dto.NewMoney(quote.SourceMoney()),
		TargetAmount:     dto.NewMoney(quote.TargetMoney()),
		Rate:             quote.FXRate.String(),
		RateDisplay:      result.Selected.Rate.String(),
		FeeTotal:         dto.NewMoney(quote.FeeTotalMoney()),
		Fees:             selected.Fees,
		ExpiresAt:        quote.ExpiresAt,
		SecondsRemaining: quote.SecondsRemaining(now),
		Selected:         selected,
		Alternatives:     alternatives,
	}
}

// routeResponse maps one funding route onto the wire format.
func routeResponse(route *service.Route) dto.RouteResponse {
	fees := make([]dto.FeeLineResponse, 0, len(route.Fees))

	for _, fee := range route.Fees {
		line := dto.FeeLineResponse{
			Kind:        string(fee.Kind),
			Amount:      dto.NewMoney(fee.Amount),
			RateBPS:     fee.RateBPS,
			Description: fee.Description,
		}
		if fee.RateBPS != nil {
			percent := domain.BasisPoints(*fee.RateBPS).Percent()
			line.RatePercent = &percent
		}
		fees = append(fees, line)
	}

	return dto.RouteResponse{
		WalletID:     route.WalletID.String(),
		SourceAsset:  route.SourceAsset.String(),
		SourceAmount: dto.NewMoney(route.SourceAmount),
		TargetAmount: dto.NewMoney(route.TargetAmount),
		Rate:         route.Rate.Value.String(),
		RateDisplay:  route.Rate.String(),
		Fees:         fees,
		FeeTotal:     dto.NewMoney(route.FeeTotal),
		Sufficient:   route.Sufficient,
		Available:    dto.NewMoney(route.Available),
	}
}
