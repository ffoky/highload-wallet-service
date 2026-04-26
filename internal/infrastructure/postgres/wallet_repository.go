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

var (
	//go:embed queries/select_idemp_key.sql
	checkIdempotencyQuery string

	//go:embed queries/insert_op.sql
	logOperationQuery string

	//go:embed queries/deposit.sql
	depositQuery string

	//go:embed queries/withdraw.sql
	withdrawQuery string

	//go:embed queries/get_balance.sql
	getBalanceQuery string

	//go:embed queries/select_lock.sql
	advisoryLockQuery string
)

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
		return r.execIdempotent(ctx, id, amount, domain.OperationDeposit, idempotencyKey)
	})
}

func (r *WalletRepository) WithdrawIdempotent(
	ctx context.Context,
	id uuid.UUID,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	return withRetry(ctx, func(ctx context.Context) (int64, error) {
		return r.execIdempotent(ctx, id, -amount, domain.OperationWithdraw, idempotencyKey)
	})
}

func (r *WalletRepository) execIdempotent(
	ctx context.Context,
	id uuid.UUID,
	amount int64,
	opType domain.OperationType,
	idempotencyKey uuid.UUID,
) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err = r.acquireAdvisoryLock(ctx, tx, idempotencyKey); err != nil {
		return 0, err
	}

	if cached, ok, errDuplicate := r.checkDuplicate(ctx, tx, idempotencyKey); errDuplicate != nil {
		return 0, errDuplicate
	} else if ok {
		return cached, domain.ErrDuplicateOperation
	}

	balance, err := r.applyBalanceChange(ctx, tx, id, amount, opType)
	if err != nil {
		return 0, err
	}

	if err = r.logOperation(ctx, tx, idempotencyKey, id, opType, amount, balance); err != nil {
		return 0, err
	}

	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return balance, nil
}

func (r *WalletRepository) acquireAdvisoryLock(ctx context.Context, tx pgx.Tx, key uuid.UUID) error {
	if _, err := tx.Exec(ctx, advisoryLockQuery, uuidToAdvisoryKey(key)); err != nil {
		return fmt.Errorf("advisory lock: %w", err)
	}
	return nil
}

func (r *WalletRepository) checkDuplicate(ctx context.Context, tx pgx.Tx, key uuid.UUID) (int64, bool, error) {
	var cached int64
	err := tx.QueryRow(ctx, checkIdempotencyQuery, key).Scan(&cached)
	if err == nil {
		return cached, true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("check idempotency: %w", err)
}

func (r *WalletRepository) applyBalanceChange(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	amount int64,
	opType domain.OperationType,
) (int64, error) {
	var balance int64
	err := tx.QueryRow(ctx, depositQuery, amount, id).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrWalletNotFound
		}
		return 0, fmt.Errorf("%s: %w", opType, err)
	}
	return balance, nil
}

func (r *WalletRepository) logOperation(
	ctx context.Context,
	tx pgx.Tx,
	key uuid.UUID,
	id uuid.UUID,
	opType domain.OperationType,
	amount int64,
	balance int64,
) error {
	if _, err := tx.Exec(ctx, logOperationQuery, key, id, string(opType), absInt64(amount), balance); err != nil {
		return fmt.Errorf("log operation: %w", err)
	}
	return nil
}

// uuidToAdvisoryKey преобразует первые 8 байт UUID в int64 для pg_advisory_xact_lock.
// Postgres advisory lock принимает int64, берём старшие байты UUID как ключ.
func uuidToAdvisoryKey(id uuid.UUID) int64 {
	return int64(id[0])<<56 |
		int64(id[1])<<48 |
		int64(id[2])<<40 |
		int64(id[3])<<32 |
		int64(id[4])<<24 |
		int64(id[5])<<16 |
		int64(id[6])<<8 |
		int64(id[7])
}

func absInt64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
