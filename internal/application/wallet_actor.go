package application

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"wallet/internal/domain"
)

type ActorRegistry interface {
	Perform(ctx context.Context, walletID uuid.UUID, op domain.OperationType, amount int64, key uuid.UUID) (int64, error)
	GetBalance(ctx context.Context, walletID uuid.UUID) (int64, error)
}

type WalletActorService struct {
	registry ActorRegistry
}

func NewWalletActorService(registry ActorRegistry) *WalletActorService {
	return &WalletActorService{registry: registry}
}

func (s *WalletActorService) PerformOperation(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
) (int64, error) {
	return s.PerformOperationIdempotent(ctx, id, op, amount, uuid.New())
}

func (s *WalletActorService) PerformOperationIdempotent(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	if err := domain.ValidateAmount(amount); err != nil {
		return 0, fmt.Errorf("valudate amount: %w", err)
	}
	if err := op.Validate(); err != nil {
		return 0, fmt.Errorf("valudate: %w", err)
	}

	balance, err := s.registry.Perform(ctx, id, op, amount, idempotencyKey)
	if err != nil {
		return 0, fmt.Errorf("perform: %w", err)
	}
	return balance, nil
}

func (s *WalletActorService) GetBalance(ctx context.Context, id uuid.UUID) (int64, error) {
	balance, err := s.registry.GetBalance(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("get balance: %w", err)
	}
	return balance, nil
}
