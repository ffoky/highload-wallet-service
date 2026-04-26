package postgres

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"wallet/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	//go:embed queries/insert_ledger_entry.sql
	insertLedgerEntrySQL string

	//go:embed queries/upsert_wallet_balance.sql
	upsertWalletBalanceSQL string
)

type LedgerRepository struct {
	pool *pgxpool.Pool
}

func NewLedgerRepository(pool *pgxpool.Pool) *LedgerRepository {
	return &LedgerRepository{pool: pool}
}

// FlushEntries отправляет накопленные записи в БД
func (r *LedgerRepository) FlushEntries(
	ctx context.Context,
	entries []domain.LedgerEntry,
	walletID uuid.UUID,
	newBalance int64,
) error {
	if len(entries) == 0 {
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	batch := &pgx.Batch{}
	for _, e := range entries {
		batch.Queue(insertLedgerEntrySQL, e.WalletID, e.Amount, e.OperationType, e.IdempotencyKey)
	}
	batch.Queue(upsertWalletBalanceSQL, walletID, newBalance)

	results := tx.SendBatch(ctx, batch)
	for range len(entries) + 1 {
		if _, err = results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("batch exec: %w", err)
		}
	}
	if err = results.Close(); err != nil {
		return fmt.Errorf("close batch: %w", err)
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (r *LedgerRepository) LoadBalance(ctx context.Context, walletID uuid.UUID) (int64, bool, error) {
	var balance int64
	err := r.pool.QueryRow(ctx, getBalanceQuery, walletID).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("load balance: %w", err)
	}
	return balance, true, nil
}
