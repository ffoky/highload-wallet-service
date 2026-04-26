package postgres_test

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"wallet/internal/domain"
	"wallet/internal/infrastructure/postgres"
)

//go:embed testdata/insert.sql
var insertQuery string

func setupPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx,
		"postgres:18-alpine",
		tcpostgres.WithDatabase("wallets"),
		tcpostgres.WithUsername("wallet"),
		tcpostgres.WithPassword("wallet"),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.MaxConns = 50

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	schema, err := os.ReadFile(filepath.Join("testdata", "schema.sql"))
	require.NoError(t, err)

	_, err = pool.Exec(ctx, string(schema))
	require.NoError(t, err)

	return pool
}

func seedWallet(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, balance int64) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		insertQuery, id, balance)
	require.NoError(t, err)
}

func TestWalletRepository_Deposit(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		id := uuid.New()
		seedWallet(t, pool, id, 1000)

		balance, err := repo.Deposit(ctx, id, 500)
		require.NoError(t, err)
		require.Equal(t, int64(1500), balance)
	})

	t.Run("wallet not found", func(t *testing.T) {
		_, err := repo.Deposit(ctx, uuid.New(), 500)
		require.ErrorIs(t, err, domain.ErrWalletNotFound)
	})
}

func TestWalletRepository_Withdraw(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		id := uuid.New()
		seedWallet(t, pool, id, 1000)

		balance, err := repo.Withdraw(ctx, id, 300)
		require.NoError(t, err)
		require.Equal(t, int64(700), balance)
	})

	t.Run("insufficient funds", func(t *testing.T) {
		id := uuid.New()
		seedWallet(t, pool, id, 100)

		_, err := repo.Withdraw(ctx, id, 500)
		require.ErrorIs(t, err, domain.ErrInsufficientFunds)

		balance, err := repo.GetBalance(ctx, id)
		require.NoError(t, err)
		require.Equal(t, int64(100), balance)
	})

	t.Run("wallet not found", func(t *testing.T) {
		_, err := repo.Withdraw(ctx, uuid.New(), 100)
		require.ErrorIs(t, err, domain.ErrWalletNotFound)
	})
}

func TestWalletRepository_GetBalance(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		id := uuid.New()
		seedWallet(t, pool, id, 2500)

		balance, err := repo.GetBalance(ctx, id)
		require.NoError(t, err)
		require.Equal(t, int64(2500), balance)
	})

	t.Run("not found", func(t *testing.T) {
		_, err := repo.GetBalance(ctx, uuid.New())
		require.ErrorIs(t, err, domain.ErrWalletNotFound)
	})
}

func TestWalletRepository_ConcurrentWithdraw(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	const (
		initialBalance = 500
		concurrency    = 1000
		withdrawAmount = 1
	)

	id := uuid.New()
	seedWallet(t, pool, id, initialBalance)

	var (
		successCount atomic.Int64
		insufficient atomic.Int64
		otherErrors  atomic.Int64
		wg           sync.WaitGroup
	)

	start := make(chan struct{})
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.Withdraw(ctx, id, withdrawAmount)
			switch {
			case err == nil:
				successCount.Add(1)
			case errors.Is(err, domain.ErrInsufficientFunds):
				insufficient.Add(1)
			default:
				otherErrors.Add(1)
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	finalBalance, err := repo.GetBalance(ctx, id)
	require.NoError(t, err)

	require.Equal(t, int64(0), otherErrors.Load(), "no unexpected errors allowed")
	require.Equal(t, int64(initialBalance), successCount.Load(), "expected exactly %d successful withdrawals", initialBalance)
	require.Equal(t, int64(concurrency-initialBalance), insufficient.Load(), "expected exactly %d rejections", concurrency-initialBalance)
	require.Equal(t, int64(0), finalBalance, "final balance must be zero")
}

func TestWalletRepository_ConcurrentMixedOperations(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	id := uuid.New()
	seedWallet(t, pool, id, 0)

	const (
		deposits    = 500
		withdrawals = 500
		depositAmt  = 10
		withdrawAmt = 5
	)

	var wg sync.WaitGroup
	start := make(chan struct{})

	for range deposits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.Deposit(ctx, id, depositAmt)
			if err != nil {
				t.Errorf("deposit failed: %v", err)
			}
		}()
	}

	for range withdrawals {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.Withdraw(ctx, id, withdrawAmt)
			if err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("unexpected withdraw error: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	finalBalance, err := repo.GetBalance(ctx, id)
	require.NoError(t, err)

	expectedMax := int64(deposits * depositAmt)
	expectedMin := int64(deposits*depositAmt - withdrawals*withdrawAmt)
	require.GreaterOrEqual(t, finalBalance, expectedMin)
	require.LessOrEqual(t, finalBalance, expectedMax)

	t.Logf("final balance after %d deposits and %d withdrawals: %d (range [%d, %d])",
		deposits, withdrawals, finalBalance, expectedMin, expectedMax)
}

func TestWalletRepository_DepositIdempotent(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	t.Run("first call executes operation", func(t *testing.T) {
		id := uuid.New()
		key := uuid.New()
		seedWallet(t, pool, id, 1000)

		balance, err := repo.DepositIdempotent(ctx, id, 500, key)
		require.NoError(t, err)
		require.Equal(t, int64(1500), balance)
	})

	t.Run("second call with same key returns cached result", func(t *testing.T) {
		id := uuid.New()
		key := uuid.New()
		seedWallet(t, pool, id, 1000)

		balance1, err := repo.DepositIdempotent(ctx, id, 500, key)
		require.NoError(t, err)
		require.Equal(t, int64(1500), balance1)

		balance2, err := repo.DepositIdempotent(ctx, id, 500, key)
		require.ErrorIs(t, err, domain.ErrDuplicateOperation)
		require.Equal(t, int64(1500), balance2)

		actualBalance, err := repo.GetBalance(ctx, id)
		require.NoError(t, err)
		require.Equal(t, int64(1500), actualBalance, "balance must not change on duplicate")
	})

	t.Run("different keys execute independently", func(t *testing.T) {
		id := uuid.New()
		seedWallet(t, pool, id, 0)

		_, err := repo.DepositIdempotent(ctx, id, 100, uuid.New())
		require.NoError(t, err)

		_, err = repo.DepositIdempotent(ctx, id, 200, uuid.New())
		require.NoError(t, err)

		balance, err := repo.GetBalance(ctx, id)
		require.NoError(t, err)
		require.Equal(t, int64(300), balance)
	})
}

func TestWalletRepository_ConcurrentIdempotentDeposit(t *testing.T) {
	pool := setupPostgres(t)
	repo := postgres.NewWalletRepository(pool)
	ctx := context.Background()

	const concurrency = 100
	id := uuid.New()
	key := uuid.New()
	seedWallet(t, pool, id, 0)

	var wg sync.WaitGroup
	start := make(chan struct{})
	successes := atomic.Int64{}
	duplicates := atomic.Int64{}

	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.DepositIdempotent(ctx, id, 100, key)
			switch {
			case err == nil:
				successes.Add(1)
			case errors.Is(err, domain.ErrDuplicateOperation):
				duplicates.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	balance, err := repo.GetBalance(ctx, id)
	require.NoError(t, err)

	require.Equal(t, int64(1), successes.Load(), "exactly one operation must succeed")
	require.Equal(t, int64(concurrency-1), duplicates.Load(), "rest must be duplicates")
	require.Equal(t, int64(100), balance, "balance must reflect exactly one deposit")
}

func generatedTests() error {
	return errors.New("anchor for future test helpers")
}

var _ = generatedTests
