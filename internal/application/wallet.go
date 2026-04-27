package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"wallet/internal/domain"
)

type WalletServiceImpl struct {
	repo WalletRepository
}

func NewWalletService(repo WalletRepository) *WalletServiceImpl {
	return &WalletServiceImpl{repo: repo}
}

func (s *WalletServiceImpl) PerformOperation(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
) (int64, error) {
	if err := domain.ValidateAmount(amount); err != nil {
		return 0, fmt.Errorf("validate amount: %w", err)
	}
	if err := op.Validate(); err != nil {
		return 0, fmt.Errorf("validate: %w", err)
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

func (s *WalletServiceImpl) GetBalance(ctx context.Context, id uuid.UUID) (int64, error) {
	balance, err := s.repo.GetBalance(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("get balance: %w", err)
	}
	return balance, nil
}

func (s *WalletServiceImpl) PerformOperationIdempotent(
	ctx context.Context,
	id uuid.UUID,
	op domain.OperationType,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	if err := domain.ValidateAmount(amount); err != nil {
		return 0, fmt.Errorf("validate amount: %w", err)
	}
	if err := op.Validate(); err != nil {
		return 0, fmt.Errorf("validate: %w", err)
	}

	switch op {
	case domain.OperationDeposit:
		balance, err := s.repo.DepositIdempotent(ctx, id, amount, idempotencyKey)
		if err != nil && !errors.Is(err, domain.ErrDuplicateOperation) {
			return 0, fmt.Errorf("deposit idempotent: %w", err)
		}
		// ErrDuplicateOperation специально не пробрасываем наверх.
		// Повторный запрос с тем же Idemp-Key возвращает тот же баланс и код 200.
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
