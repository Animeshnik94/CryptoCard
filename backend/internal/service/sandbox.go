package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/cryptocard/backend/internal/domain"
	"github.com/cryptocard/backend/internal/provider"
)

// DepositSimulator is implemented by a custodian that can fabricate a transfer.
//
// Only the mock custodian satisfies it. Declaring the capability as an
// interface rather than type-asserting to the mock keeps the sandbox path
// honest: a real custodian simply does not implement it, so the endpoint cannot
// accidentally be wired to production infrastructure.
type DepositSimulator interface {
	SimulateDeposit(network domain.Network, txHash string, confirmedAgo time.Duration)
}

// SimulateTransfer fabricates an inbound deposit for development and testing.
//
// It takes exactly the same path a real deposit does — the address is resolved,
// the transfer is recorded, confirmations are tracked and the credit goes
// through the ledger — so exercising it proves the real flow works, not a
// parallel one that only exists in the sandbox.
func (s *DepositService) SimulateTransfer(
	ctx context.Context,
	userID uuid.UUID,
	amount domain.Money,
	network domain.Network,
	confirmed bool,
	fromAddress string,
) (*domain.Deposit, error) {
	simulator, ok := s.custodian.(DepositSimulator)
	if !ok {
		return nil, domain.ErrNotFound.WithMessage("The requested endpoint does not exist.")
	}

	if !amount.IsPositive() {
		return nil, domain.ErrValidation.WithMessage("The amount must be greater than zero.")
	}
	if !network.SupportsAsset(amount.Asset) {
		return nil, domain.ErrNetworkNotSupported.WithMessage(
			"%s cannot be deposited on %s.", amount.Asset, network.DisplayName())
	}

	address, err := s.GetAddress(ctx, userID, amount.Asset, network)
	if err != nil {
		return nil, err
	}

	txHash, err := randomTxHash(network)
	if err != nil {
		return nil, domain.ErrInternal.WithCause(err)
	}

	required := s.custody.RequiredConfirmations(network.String())

	// Backdate the simulated transfer far enough that the custodian reports it
	// as fully confirmed, or leave it fresh so the app can watch the
	// confirmation progress advance.
	confirmations := 0
	if confirmed {
		simulator.SimulateDeposit(network, txHash, 24*time.Hour)
		confirmations = required
	} else {
		simulator.SimulateDeposit(network, txHash, 0)
	}

	if fromAddress == "" {
		fromAddress = "0xsimulated0000000000000000000000000000000"
	}

	deposit, err := s.RecordTransfer(ctx, provider.ObservedTransfer{
		Network:       network,
		Asset:         amount.Asset,
		ToAddress:     address.Address,
		FromAddress:   fromAddress,
		Amount:        amount,
		TxHash:        txHash,
		OutputIndex:   0,
		Confirmations: confirmations,
		ObservedAt:    s.clock.Now(),
	})
	if err != nil {
		return nil, err
	}

	// A fully confirmed simulated deposit credits immediately, so a developer
	// does not have to wait for the polling worker to come round.
	if confirmed {
		if _, err := s.CreditIfConfirmed(ctx, deposit.ID); err != nil {
			return nil, err
		}

		refreshed, err := s.repos.Deposits.FindByID(ctx, deposit.ID)
		if err != nil {
			return nil, err
		}
		return refreshed, nil
	}

	return deposit, nil
}

// randomTxHash builds a transaction hash in the right format for its chain.
func randomTxHash(network domain.Network) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sandbox: generate tx hash: %w", err)
	}

	switch network {
	case domain.NetworkTron:
		// Tron hashes carry no 0x prefix.
		return hex.EncodeToString(raw), nil
	case domain.NetworkSolana:
		// Solana signatures are base58, but hex is unambiguous and the sandbox
		// only needs uniqueness and a stable format.
		return hex.EncodeToString(raw), nil
	default:
		return "0x" + hex.EncodeToString(raw), nil
	}
}
