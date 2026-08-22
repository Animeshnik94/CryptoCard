// Package postgres implements the repository contracts on top of GORM and
// PostgreSQL.
//
// Two rules hold throughout this package:
//
//   - A method that takes a *gorm.DB participates in the caller's transaction.
//     Passing nil falls back to a standalone connection, which is correct only
//     for reads and for writes that stand alone.
//   - GORM errors never escape. Every method translates them into a domain
//     error, so no layer above this one has to know which ORM is in use.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/cryptocard/backend/internal/domain"
	pgplatform "github.com/cryptocard/backend/internal/platform/postgres"
	"github.com/cryptocard/backend/internal/repository"
)

// base carries the shared connection handle for every repository.
type base struct {
	db *pgplatform.DB
}

// conn picks the transaction handle when one is supplied, and the pooled
// connection otherwise.
func (b *base) conn(ctx context.Context, tx *gorm.DB) *gorm.DB {
	if tx != nil {
		return tx.WithContext(ctx)
	}
	return b.db.WithContext(ctx)
}

// PostgreSQL error codes worth handling by name rather than by string match.
const (
	pgCodeUniqueViolation     = "23505"
	pgCodeCheckViolation      = "23514"
	pgCodeForeignKeyViolation = "23503"
	pgCodeNotNullViolation    = "23502"
	pgCodeRestrictViolation   = "2F004" // raised by the append-only triggers
	pgCodeSerializationFail   = "40001"
	pgCodeDeadlockDetected    = "40P01"
	pgCodeLockNotAvailable    = "55P03"
)

// pgError extracts the PostgreSQL error, if this is one.
func pgError(err error) (*pgconn.PgError, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr, true
	}
	return nil, false
}

// isUniqueViolation reports whether err is a unique-constraint violation, and
// on which constraint. The constraint name lets a caller tell "this email is
// taken" apart from "this deposit was already recorded".
func isUniqueViolation(err error) (string, bool) {
	if pgErr, ok := pgError(err); ok && pgErr.Code == pgCodeUniqueViolation {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// isCheckViolation reports whether err is a CHECK-constraint violation.
func isCheckViolation(err error) (string, bool) {
	if pgErr, ok := pgError(err); ok && pgErr.Code == pgCodeCheckViolation {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// isRetryable reports whether err is a transient concurrency failure that the
// caller may safely retry: a serialisation conflict, a deadlock, or a lock
// timeout. These are expected under load, not bugs.
func isRetryable(err error) bool {
	pgErr, ok := pgError(err)
	if !ok {
		return false
	}
	switch pgErr.Code {
	case pgCodeSerializationFail, pgCodeDeadlockDetected, pgCodeLockNotAvailable:
		return true
	default:
		return false
	}
}

// translate converts a database error into a domain error.
//
// The original error is kept as the cause so it reaches the logs, while the
// message returned to the client stays free of SQL and column names.
func translate(err error, operation string) error {
	if err == nil {
		return nil
	}

	if pgplatform.ErrNoRows(err) {
		return domain.ErrNotFound.WithCause(fmt.Errorf("%s: %w", operation, err))
	}

	if constraint, ok := isUniqueViolation(err); ok {
		switch constraint {
		case "users_email_active_key":
			return domain.ErrEmailTaken.WithCause(err)
		case "deposits_chain_identity_key":
			return domain.ErrDepositDuplicate.WithCause(err)
		case "transactions_provider_tx_key":
			return domain.ErrConflict.
				WithMessage("This transaction has already been recorded.").
				WithCause(err)
		case "idempotency_keys_user_key_endpoint_key":
			return domain.ErrIdempotencyConflict.WithCause(err)
		default:
			return domain.ErrConflict.
				WithMessage("This record already exists.").
				WithCause(fmt.Errorf("%s: unique violation on %s: %w", operation, constraint, err))
		}
	}

	if constraint, ok := isCheckViolation(err); ok {
		switch constraint {
		case "wallets_non_negative_check", "wallets_locked_within_balance_check":
			return domain.ErrInsufficientFunds.WithCause(err)
		default:
			// A CHECK the application should have enforced first. Surfacing it
			// as an internal error is correct: the request was let through by a
			// missing validation, which is a bug worth seeing in the logs.
			return domain.ErrInternal.WithCause(
				fmt.Errorf("%s: check violation on %s: %w", operation, constraint, err))
		}
	}

	if pgErr, ok := pgError(err); ok {
		switch pgErr.Code {
		case pgCodeRestrictViolation:
			return domain.ErrInternal.WithCause(fmt.Errorf(
				"%s: attempted to mutate an append-only table: %w", operation, err))
		case pgCodeForeignKeyViolation:
			return domain.ErrNotFound.
				WithMessage("A referenced record does not exist.").
				WithCause(fmt.Errorf("%s: %w", operation, err))
		case pgCodeNotNullViolation:
			return domain.ErrValidation.
				WithMessage("A required value is missing.").
				WithCause(fmt.Errorf("%s: %w", operation, err))
		}
	}

	if isRetryable(err) {
		return domain.ErrUnavailable.
			WithMessage("The request could not be completed. Please try again.").
			WithCause(fmt.Errorf("%s: %w", operation, err))
	}

	return domain.ErrInternal.WithCause(fmt.Errorf("%s: %w", operation, err))
}

// pgNoRows reports whether err is GORM's "record not found".
func pgNoRows(err error) bool { return pgplatform.ErrNoRows(err) }

// Pagination bounds. A caller that asks for everything gets a page instead:
// an unbounded query against the transaction history would happily try to
// serialise a million rows.
const (
	defaultPageLimit = 50
	maxPageLimit     = 200
)

// clampLimit keeps a client-supplied page size inside sane bounds.
func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultPageLimit
	case limit > maxPageLimit:
		return maxPageLimit
	default:
		return limit
	}
}

// txManager implements repository.TxManager.
type txManager struct {
	db *pgplatform.DB
}

// Transaction runs fn inside one database transaction.
func (m *txManager) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if err := m.db.Transaction(ctx, fn); err != nil {
		// A domain error raised inside fn passes through unchanged; only a
		// genuine database failure is translated.
		var domainErr *domain.Error
		if errors.As(err, &domainErr) {
			return err
		}
		return translate(err, "transaction")
	}
	return nil
}

// NewRegistry wires every repository against one database handle.
func NewRegistry(db *pgplatform.DB) *repository.Registry {
	shared := base{db: db}

	return &repository.Registry{
		TxManager:     &txManager{db: db},
		Users:         &userRepository{base: shared},
		RefreshTokens: &refreshTokenRepository{base: shared},
		Wallets:       &walletRepository{base: shared},
		Ledger:        &ledgerRepository{base: shared},
		Cards:         &cardRepository{base: shared},
		Deposits:      &depositRepository{base: shared},
		Transactions:  &transactionRepository{base: shared},
		Quotes:        &quoteRepository{base: shared},
		FX:            &fxRepository{base: shared},
		Idempotency:   &idempotencyRepository{base: shared},
		Audit:         &auditRepository{base: shared},
		Webhooks:      &webhookRepository{base: shared},
	}
}
