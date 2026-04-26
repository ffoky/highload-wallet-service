package httphandler

import (
	"context"
	"wallet/internal/domain"

	"github.com/google/uuid"
)

//go:generate mockgen -source=handler.go -destination=mocks/wallet_service_mock.go -package=mocks

type WalletService interface {
	PerformOperation(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64) (int64, error)
	PerformOperationIdempotent(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64, key uuid.UUID) (int64, error)
	GetBalance(ctx context.Context, id uuid.UUID) (int64, error)
}
