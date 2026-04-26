package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"wallet/internal/domain"
)

type WalletService struct {
	repo WalletRepository
}

func NewWalletService(repo WalletRepository) *WalletService {
	return &WalletService{repo: repo}
}

func (s *WalletService) PerformOperation(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
) (int64, error) {
	if amount <= 0 {
		return 0, domain.ErrInvalidAmount
	}

	switch op {
	case domain.OperationDeposit:
		balance, err := s.repo.Deposit(ctx, id, amount)
		if err != nil {
			return 0, fmt.Errorf("deposit: %w", err)
		}
		return balance, nil
	case domain.OperationWithdraw:
		balance, err := s.repo.Withdraw(ctx, id, amount)
		if err != nil {
			return 0, fmt.Errorf("withdraw: %w", err)
		}
		return balance, nil
	default:
		return 0, fmt.Errorf("%w: %s", domain.ErrInvalidOperation, op)
	}
}

func (s *WalletService) GetBalance(ctx context.Context, id uuid.UUID) (int64, error) {
	balance, err := s.repo.GetBalance(ctx, id)
	if err != nil {
		return -1, fmt.Errorf("get balance: %w", err)
	}
	return balance, nil
}

func (s *WalletService) PerformOperationIdempotent(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	if amount <= 0 {
		return 0, domain.ErrInvalidAmount
	}

	switch op {
	case domain.OperationDeposit:
		balance, err := s.repo.DepositIdempotent(ctx, id, amount, idempotencyKey)
		if err != nil && !errors.Is(err, domain.ErrDuplicateOperation) {
			return 0, fmt.Errorf("deposit idempotent: %w", err)
		}
		return balance, nil
	case domain.OperationWithdraw:
		balance, err := s.repo.WithdrawIdempotent(ctx, id, amount, idempotencyKey)
		if err != nil && !errors.Is(err, domain.ErrDuplicateOperation) {
			return 0, fmt.Errorf("withdraw idempotent: %w", err)
		}
		return balance, nil
	default:
		return 0, fmt.Errorf("%w: %s", domain.ErrInvalidOperation, op)
	}
}
