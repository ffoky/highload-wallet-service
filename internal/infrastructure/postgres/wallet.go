package postgres

import (
	"context"
	"errors"
	"fmt"

	_ "embed"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wallet/internal/domain"
)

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
		var (
			exists     bool
			newBalance *int64
		)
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
