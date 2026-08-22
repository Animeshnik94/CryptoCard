package handler

import (
	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// WalletHandler serves the balance screen.
type WalletHandler struct {
	base
	wallet *service.WalletService
}

// NewWalletHandler builds the wallet handler.
func NewWalletHandler(wallet *service.WalletService, val *validator.Validator) *WalletHandler {
	return &WalletHandler{
		base:   base{validator: val},
		wallet: wallet,
	}
}

// GetPortfolio handles GET /v1/wallets.
//
// This is the Home screen's single request: every balance, each valued in the
// display currency, plus the total. One round trip rather than one per asset.
func (h *WalletHandler) GetPortfolio(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	portfolio, err := h.wallet.GetPortfolio(c.UserContext(), userID)
	if err != nil {
		return err
	}

	balances := make([]dto.BalanceResponse, 0, len(portfolio.Balances))
	for i := range portfolio.Balances {
		balances = append(balances, balanceResponse(&portfolio.Balances[i]))
	}

	return ok(c, dto.PortfolioResponse{
		DisplayCurrency: portfolio.DisplayCurrency.String(),
		TotalValue:      dto.NewMoney(portfolio.TotalValue),
		Balances:        balances,
		Partial:         portfolio.Partial,
	})
}

// GetBalance handles GET /v1/wallets/:asset.
func (h *WalletHandler) GetBalance(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	asset, err := domain.ParseAssetCode(c.Params("asset"))
	if err != nil {
		return err
	}

	balance, err := h.wallet.GetBalance(c.UserContext(), userID, asset)
	if err != nil {
		return err
	}

	return ok(c, balanceResponse(balance))
}

// ListAssets handles GET /v1/assets.
//
// Public: the app needs the supported asset list before a user signs in, to
// render the onboarding screens.
func (h *WalletHandler) ListAssets(c *fiber.Ctx) error {
	assets := domain.SupportedAssets()

	type assetResponse struct {
		Code     string              `json:"code"`
		Name     string              `json:"name"`
		Kind     string              `json:"kind"`
		Decimals int32               `json:"decimals"`
		Networks []dto.NetworkOption `json:"networks,omitempty"`
	}

	out := make([]assetResponse, 0, len(assets))

	for _, asset := range assets {
		entry := assetResponse{
			Code:     asset.String(),
			Name:     asset.DisplayName(),
			Kind:     string(asset.Kind()),
			Decimals: asset.Decimals(),
		}

		for _, network := range domain.NetworksForAsset(asset) {
			entry.Networks = append(entry.Networks, dto.NetworkOption{
				Network: network.String(),
				Name:    network.DisplayName(),
			})
		}

		out = append(out, entry)
	}

	return ok(c, out)
}

// balanceResponse maps a balance onto the wire format.
func balanceResponse(balance *service.Balance) dto.BalanceResponse {
	response := dto.BalanceResponse{
		WalletID:       balance.WalletID.String(),
		Asset:          balance.Asset.String(),
		AssetName:      balance.Asset.DisplayName(),
		IsCrypto:       balance.Asset.IsCrypto(),
		Total:          dto.NewMoney(balance.Total),
		Available:      dto.NewMoney(balance.Available),
		Locked:         dto.NewMoney(balance.Locked),
		ValueInDisplay: dto.NewMoneyPtr(balance.ValueInDisplay),
	}

	if balance.Rate != nil {
		rate := balance.Rate.Value.String()
		response.Rate = &rate
	}

	return response
}
