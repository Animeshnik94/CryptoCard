package handler

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// TransactionHandler serves the history screen.
type TransactionHandler struct {
	base
	transactions *service.TransactionService
	profiles     *service.ProfileService
}

// NewTransactionHandler builds the transaction handler.
func NewTransactionHandler(
	transactions *service.TransactionService,
	profiles *service.ProfileService,
	val *validator.Validator,
) *TransactionHandler {
	return &TransactionHandler{
		base:         base{validator: val},
		transactions: transactions,
		profiles:     profiles,
	}
}

// List handles GET /v1/transactions.
//
// Filters arrive as query parameters: type, status, card_id, asset, from, to
// and search. Anything unrecognised is ignored rather than rejected, so an
// older client cannot be broken by a filter it does not know about.
func (h *TransactionHandler) List(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	limit, offset := pagination(c)

	filter := service.HistoryFilter{
		From:   queryTime(c, "from"),
		To:     queryTime(c, "to"),
		Limit:  limit,
		Offset: offset,
	}

	for _, raw := range queryCSV(c, "type") {
		filter.Types = append(filter.Types, domain.TransactionType(raw))
	}
	for _, raw := range queryCSV(c, "status") {
		filter.Statuses = append(filter.Statuses, domain.TransactionStatus(raw))
	}

	if raw := c.Query("card_id"); raw != "" {
		cardID, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			return domain.ErrValidation.WithMessage("card_id is not a valid identifier.")
		}
		filter.CardID = &cardID
	}

	if raw := c.Query("asset"); raw != "" {
		asset, parseErr := domain.ParseAssetCode(raw)
		if parseErr != nil {
			return parseErr
		}
		filter.Asset = &asset
	}

	if raw := c.Query("search"); raw != "" {
		filter.Search = &raw
	}

	page, err := h.transactions.List(c.UserContext(), userID, filter)
	if err != nil {
		return err
	}

	out := make([]dto.TransactionResponse, 0, len(page.Transactions))
	for i := range page.Transactions {
		out = append(out, dto.NewTransaction(&page.Transactions[i]))
	}

	return paginated(c, out, &dto.Meta{
		Total:   page.Total,
		Limit:   page.Limit,
		Offset:  page.Offset,
		HasMore: page.HasMore,
	})
}

// Get handles GET /v1/transactions/:id.
func (h *TransactionHandler) Get(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	transactionID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	transaction, err := h.transactions.Get(c.UserContext(), userID, transactionID)
	if err != nil {
		return err
	}

	return ok(c, dto.NewTransaction(transaction))
}

// LedgerEntries handles GET /v1/transactions/:id/ledger.
//
// Exposes the raw double-entry postings behind a transaction. A user can see
// exactly how the money moved, and support can answer "where did my money go"
// with the actual record rather than a reconstruction of it.
func (h *TransactionHandler) LedgerEntries(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	transactionID, err := pathUUID(c, "id")
	if err != nil {
		return err
	}

	entries, err := h.transactions.LedgerEntries(c.UserContext(), userID, transactionID)
	if err != nil {
		return err
	}

	type entryResponse struct {
		Direction    string            `json:"direction"`
		Amount       dto.MoneyResponse `json:"amount"`
		BalanceAfter dto.MoneyResponse `json:"balance_after"`
		Reason       string            `json:"reason"`
		CreatedAt    time.Time         `json:"created_at"`
	}

	out := make([]entryResponse, 0, len(entries))
	for i := range entries {
		entry := &entries[i]
		out = append(out, entryResponse{
			Direction:    string(entry.Direction),
			Amount:       dto.NewMoney(entry.Money()),
			BalanceAfter: dto.NewMoney(domain.NewMoney(entry.BalanceAfter.Decimal, entry.AssetCode)),
			Reason:       string(entry.Reason),
			CreatedAt:    entry.CreatedAt,
		})
	}

	return ok(c, out)
}

// Stats handles GET /v1/transactions/stats.
//
// Backs the analytics panel in the profile screen. The window defaults to the
// last 30 days and the currency to the user's display currency.
func (h *TransactionHandler) Stats(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	to := time.Now().UTC()
	if parsed := queryTime(c, "to"); parsed != nil {
		to = *parsed
	}

	from := to.AddDate(0, 0, -30)
	if parsed := queryTime(c, "from"); parsed != nil {
		from = *parsed
	}

	if !from.Before(to) {
		return domain.ErrValidation.WithMessage("'from' must be earlier than 'to'.")
	}

	user, err := h.profiles.Get(c.UserContext(), userID)
	if err != nil {
		return err
	}

	currency := user.Profile.DisplayCurrency
	if raw := c.Query("currency"); raw != "" {
		parsed, parseErr := domain.ParseAssetCode(raw)
		if parseErr != nil {
			return parseErr
		}
		currency = parsed
	}

	stats, err := h.transactions.Summarise(c.UserContext(), userID, from, to, currency)
	if err != nil {
		return err
	}

	byCategory := make(map[string]dto.MoneyResponse, len(stats.ByCategory))
	for category, amount := range stats.ByCategory {
		byCategory[category] = dto.NewMoney(amount)
	}

	return ok(c, fiber.Map{
		"currency":      stats.Currency.String(),
		"total_spent":   dto.NewMoney(stats.TotalSpent),
		"total_fees":    dto.NewMoney(stats.TotalFees),
		"count":         stats.Count,
		"from":          stats.From,
		"to":            stats.To,
		"by_category":   byCategory,
		"largest_spend": dto.NewMoneyPtr(stats.LargestSpend),
	})
}

// ---------------------------------------------------------------------------
// Profile
// ---------------------------------------------------------------------------

// ProfileHandler serves the profile and settings screens.
type ProfileHandler struct {
	base
	profiles *service.ProfileService
}

// NewProfileHandler builds the profile handler.
func NewProfileHandler(profiles *service.ProfileService, val *validator.Validator) *ProfileHandler {
	return &ProfileHandler{
		base:     base{validator: val},
		profiles: profiles,
	}
}

// Me handles GET /v1/me.
func (h *ProfileHandler) Me(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	user, err := h.profiles.Get(c.UserContext(), userID)
	if err != nil {
		return err
	}

	return ok(c, dto.NewUser(user))
}

// UpdateProfile handles PATCH /v1/me.
func (h *ProfileHandler) UpdateProfile(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	var request dto.UpdateProfileRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	input := service.UpdateProfileInput{
		FirstName:   request.FirstName,
		LastName:    request.LastName,
		CountryCode: request.CountryCode,
		Locale:      request.Locale,
	}

	if request.DisplayCurrency != nil {
		currency, err := domain.ParseAssetCode(*request.DisplayCurrency)
		if err != nil {
			return err
		}
		input.DisplayCurrency = &currency
	}

	profile, err := h.profiles.UpdateProfile(c.UserContext(), userID, input, requestContext(c))
	if err != nil {
		return err
	}

	return ok(c, dto.NewProfile(profile))
}

// SecurityLog handles GET /v1/me/security-log.
//
// A user's own audit trail: sign-ins, card reveals, freezes. Showing people
// their own security history is how they notice an account takeover before the
// money is gone.
func (h *ProfileHandler) SecurityLog(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	limit, offset := pagination(c)

	entries, err := h.profiles.AuditTrail(c.UserContext(), userID, limit, offset)
	if err != nil {
		return err
	}

	type logEntry struct {
		Action    string    `json:"action"`
		IPAddress *string   `json:"ip_address"`
		UserAgent *string   `json:"user_agent"`
		CreatedAt time.Time `json:"created_at"`
	}

	out := make([]logEntry, 0, len(entries))
	for i := range entries {
		entry := &entries[i]

		item := logEntry{
			Action:    entry.Action,
			UserAgent: entry.UserAgent,
			CreatedAt: entry.CreatedAt,
		}
		if entry.IPAddress != nil {
			address := entry.IPAddress.String()
			item.IPAddress = &address
		}

		out = append(out, item)
	}

	return paginated(c, out, &dto.Meta{
		Limit:   limit,
		Offset:  offset,
		HasMore: len(entries) == limit,
	})
}
