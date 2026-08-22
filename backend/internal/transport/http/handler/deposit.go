package handler

import (
	"github.com/gofiber/fiber/v2"

	"github.com/cryptocard/backend/internal/config"
	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/platform/validator"
	"github.com/cryptocard/backend/internal/service"
	"github.com/cryptocard/backend/internal/transport/http/dto"
	"github.com/cryptocard/backend/internal/transport/http/middleware"
)

// DepositHandler serves the deposit screens.
type DepositHandler struct {
	base
	deposits *service.DepositService
	custody  config.CustodyConfig
}

// NewDepositHandler builds the deposit handler.
func NewDepositHandler(deposits *service.DepositService, custody config.CustodyConfig, val *validator.Validator) *DepositHandler {
	return &DepositHandler{
		base:     base{validator: val},
		deposits: deposits,
		custody:  custody,
	}
}

// GetAddress handles POST /v1/deposits/address.
//
// A POST because it may create an address at the custodian. Repeated calls for
// the same asset and network return the existing one.
func (h *DepositHandler) GetAddress(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	var request dto.DepositAddressRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	asset, err := domain.ParseAssetCode(request.Asset)
	if err != nil {
		return err
	}

	network, err := domain.ParseNetwork(request.Network)
	if err != nil {
		return err
	}

	address, err := h.deposits.GetAddress(c.UserContext(), userID, asset, network)
	if err != nil {
		return err
	}

	return ok(c, h.addressResponse(address))
}

// ListAddresses handles GET /v1/deposits/addresses.
func (h *DepositHandler) ListAddresses(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	addresses, err := h.deposits.ListAddresses(c.UserContext(), userID)
	if err != nil {
		return err
	}

	out := make([]dto.DepositAddressResponse, 0, len(addresses))
	for i := range addresses {
		out = append(out, h.addressResponse(&addresses[i]))
	}

	return ok(c, out)
}

// List handles GET /v1/deposits.
func (h *DepositHandler) List(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	limit, offset := pagination(c)

	deposits, err := h.deposits.List(c.UserContext(), userID, limit, offset)
	if err != nil {
		return err
	}

	out := make([]dto.DepositResponse, 0, len(deposits))
	for i := range deposits {
		out = append(out, dto.NewDeposit(&deposits[i]))
	}

	return paginated(c, out, &dto.Meta{
		Limit:   limit,
		Offset:  offset,
		HasMore: len(deposits) == limit,
	})
}

// addressResponse maps an address onto the wire format.
//
// The warning is not decoration. Sending the wrong token to a chain address
// destroys the funds irrecoverably, and it is the single most expensive mistake
// a user of this product can make, so the API states it explicitly rather than
// leaving it to the client to remember.
func (h *DepositHandler) addressResponse(address *domain.DepositAddress) dto.DepositAddressResponse {
	return dto.DepositAddressResponse{
		Asset:            address.AssetCode.String(),
		Network:          address.Network.String(),
		NetworkName:      address.Network.DisplayName(),
		Address:          address.Address,
		AddressTag:       address.AddressTag,
		MinConfirmations: h.custody.RequiredConfirmations(address.Network.String()),
		Warning: "Send only " + address.AssetCode.String() + " on " +
			address.Network.DisplayName() + " to this address. " +
			"Any other asset or network will be lost permanently.",
	}
}

// Simulate handles POST /v1/sandbox/deposits.
//
// Sandbox only. It fabricates an inbound transfer so the deposit and
// confirmation flow can be exercised end to end without moving real funds. The
// route is mounted only when the mock custodian is active, and the config
// validator refuses to start with mock providers outside development — two
// independent locks on the same door.
func (h *DepositHandler) Simulate(c *fiber.Ctx) error {
	userID, err := middleware.UserID(c)
	if err != nil {
		return err
	}

	var request dto.SimulateDepositRequest
	if err := h.bind(c, &request); err != nil {
		return err
	}

	asset, err := domain.ParseAssetCode(request.Asset)
	if err != nil {
		return err
	}

	network, err := domain.ParseNetwork(request.Network)
	if err != nil {
		return err
	}

	amount, err := domain.ParseMoney(request.Amount, asset)
	if err != nil {
		return err
	}

	deposit, err := h.deposits.SimulateTransfer(
		c.UserContext(), userID, amount, network, request.Confirmed, request.FromAddress)
	if err != nil {
		return err
	}

	return created(c, dto.NewDeposit(deposit))
}
