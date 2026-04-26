package application

import (
	"context"

	"github.com/google/uuid"
)

//go:generate mockgen -source=ports.go -destination=mocks/repository_mock.go -package=mocks

type WalletRepository interface {
	Deposit(ctx context.Context, id uuid.UUID, amount int64) (int64, error)
	Withdraw(ctx context.Context, id uuid.UUID, amount int64) (int64, error)
	GetBalance(ctx context.Context, id uuid.UUID) (int64, error)
	DepositIdempotent(ctx context.Context, id uuid.UUID, amount int64, key uuid.UUID) (int64, error)
	WithdrawIdempotent(ctx context.Context, id uuid.UUID, amount int64, key uuid.UUID) (int64, error)
}
