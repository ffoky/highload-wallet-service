package httphandler

import (
	"context"

	"github.com/google/uuid"

	"wallet/internal/domain"
)

//go:generate mockgen -source=wallet_service.go -destination=mocks/wallet_service_mock.go -package=mocks

type WalletService interface {
	PerformOperation(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64) (int64, error)
	PerformOperationIdempotent(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64, key uuid.UUID) (int64, error)
	GetBalance(ctx context.Context, id uuid.UUID) (int64, error)
}
