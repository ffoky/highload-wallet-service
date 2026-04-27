package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

type OperationType string

const (
	OperationDeposit  OperationType = "DEPOSIT"
	OperationWithdraw OperationType = "WITHDRAW"
)

type Wallet struct {
	ID        uuid.UUID
	Balance   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (op OperationType) Validate() error {
	switch op {
	case OperationDeposit, OperationWithdraw:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrInvalidOperation, op)
	}
}

func ValidateAmount(amount int64) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	return nil
}
