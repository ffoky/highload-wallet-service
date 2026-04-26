package postgres

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wallet/internal/domain"
)

//go:embed queries/select_idemp_key.sql
var checkIdempotencyQuery string

//go:embed queries/insert_op.sql
var logOperationQuery string

//go:embed queries/deposit.sql
var depositQuery string

//go:embed queries/withdraw.sql
var withdrawQuery string

//go:embed queries/get_balance.sql
var getBalanceQuery string

type WalletRepository struct {
	pool *pgxpool.Pool
}

func NewWalletRepository(pool *pgxpool.Pool) *WalletRepository {
	return &WalletRepository{pool: pool}
}

func (r *WalletRepository) Deposit(ctx context.Context, id uuid.UUID, amount int64) (int64, error) {
	return withRetry(ctx, func(ctx context.Context) (int64, error) {
		var balance int64
		err := r.pool.QueryRow(ctx, depositQuery, amount, id).Scan(&balance)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, domain.ErrWalletNotFound
			}
			return 0, fmt.Errorf("deposit: %w", err)
		}
		return balance, nil
	})
}

func (r *WalletRepository) Withdraw(ctx context.Context, id uuid.UUID, amount int64) (int64, error) {
	return withRetry(ctx, func(ctx context.Context) (int64, error) {
		var exists bool
		var newBalance *int64

		err := r.pool.QueryRow(ctx, withdrawQuery, amount, id).Scan(&exists, &newBalance)
		if err != nil {
			return 0, fmt.Errorf("withdraw: %w", err)
		}
		if !exists {
			return 0, domain.ErrWalletNotFound
		}
		if newBalance == nil {
			return 0, domain.ErrInsufficientFunds
		}
		return *newBalance, nil
	})
}

func (r *WalletRepository) GetBalance(ctx context.Context, id uuid.UUID) (int64, error) {
	var balance int64
	err := r.pool.QueryRow(ctx, getBalanceQuery, id).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrWalletNotFound
		}
		return 0, fmt.Errorf("get balance: %w", err)
	}
	return balance, nil
}

func (r *WalletRepository) DepositIdempotent(
	ctx context.Context,
	id uuid.UUID,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	return withRetry(ctx, func(ctx context.Context) (int64, error) {
		return r.execIdempotent(ctx, id, amount, "DEPOSIT", idempotencyKey)
	})
}

func (r *WalletRepository) WithdrawIdempotent(
	ctx context.Context,
	id uuid.UUID,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	return withRetry(ctx, func(ctx context.Context) (int64, error) {
		return r.execIdempotent(ctx, id, -amount, "WITHDRAW", idempotencyKey)
	})
}

func (r *WalletRepository) execIdempotent(
	ctx context.Context,
	id uuid.UUID,
	amount int64,
	opType string,
	idempotencyKey uuid.UUID,
) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := int64(idempotencyKey[0])<<56 |
		int64(idempotencyKey[1])<<48 |
		int64(idempotencyKey[2])<<40 |
		int64(idempotencyKey[3])<<32 |
		int64(idempotencyKey[4])<<24 |
		int64(idempotencyKey[5])<<16 |
		int64(idempotencyKey[6])<<8 |
		int64(idempotencyKey[7])

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return 0, fmt.Errorf("advisory lock: %w", err)
	}

	var cached int64
	err = tx.QueryRow(ctx, checkIdempotencyQuery, idempotencyKey).Scan(&cached)
	if err == nil {
		return cached, domain.ErrDuplicateOperation
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("check idempotency: %w", err)
	}

	var balance int64
	err = tx.QueryRow(ctx, depositQuery, amount, id).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrWalletNotFound
		}
		return 0, fmt.Errorf("%s: %w", opType, err)
	}

	absAmount := amount
	if absAmount < 0 {
		absAmount = -absAmount
	}

	if _, err = tx.Exec(ctx, logOperationQuery, idempotencyKey, id, opType, absAmount, balance); err != nil {
		return 0, fmt.Errorf("log operation: %w", err)
	}

	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}

	return balance, nil
}
