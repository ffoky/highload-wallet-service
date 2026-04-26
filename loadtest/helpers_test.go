//go:build load

package load_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	vegeta "github.com/tsenart/vegeta/v12/lib"
	"wallet/internal/infrastructure/actor"

	"wallet/internal/application"
	"wallet/internal/infrastructure/postgres"
	transporthttp "wallet/internal/transport/http"
)

//go:embed testdata/insert.sql
var insertQuery string

func setupStack(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx,
		"postgres:18-alpine",
		tcpostgres.WithDatabase("wallets"),
		tcpostgres.WithUsername("wallet"),
		tcpostgres.WithPassword("wallet"),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithCmd("postgres", "-c", "max_connections=300"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	pool := buildPool(t, ctx, container)
	applySchema(t, ctx, pool)

	srv := buildServer(t, pool)
	return srv, pool
}

func buildPool(t *testing.T, ctx context.Context, container *tcpostgres.PostgresContainer) *pgxpool.Pool {
	t.Helper()

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.MaxConns = 50
	cfg.MinConns = 10

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	return pool
}

func applySchema(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()

	schemaPath := filepath.Join("..", "internal", "infrastructure", "postgres", "testdata", "schema.sql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, string(schema))
	require.NoError(t, err)
}

func buildServer(t *testing.T, pool *pgxpool.Pool) *httptest.Server {
	t.Helper()

	repo := postgres.NewWalletRepository(pool)
	service := application.NewWalletService(repo)
	handler := transporthttp.NewHandler(service)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))

	router, err := transporthttp.NewRouter(handler, log, 10*time.Second)
	require.NoError(t, err)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv
}

func seedWallet(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, balance int64) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		insertQuery, id, balance)
	require.NoError(t, err)
}

func fetchBalance(t *testing.T, baseURL string, id uuid.UUID) int64 {
	t.Helper()

	resp, err := http.Get(fmt.Sprintf("%s/api/v1/wallets/%s", baseURL, id))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body struct {
		Balance int64 `json:"balance"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	return body.Balance
}

func buildTarget(url string, walletID uuid.UUID, op string, amount int64) vegeta.Target {
	body, _ := json.Marshal(map[string]any{
		"walletId":      walletID,
		"operationType": op,
		"amount":        amount,
	})
	return vegeta.Target{
		Method: http.MethodPost,
		URL:    url + "/api/v1/wallet",
		Body:   body,
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
}

func runAttack(
	t *testing.T,
	targeter vegeta.Targeter,
	rate int,
	duration time.Duration,
	name string,
	opts ...func(*vegeta.Attacker),
) vegeta.Metrics {
	t.Helper()

	attacker := vegeta.NewAttacker(opts...)
	var metrics vegeta.Metrics
	for res := range attacker.Attack(targeter, vegeta.Rate{Freq: rate, Per: time.Second}, duration, name) {
		metrics.Add(res)
	}
	metrics.Close()
	return metrics
}

func reportMetrics(t *testing.T, name string, m *vegeta.Metrics) {
	t.Helper()
	t.Logf("=== %s ===", name)
	t.Logf("Requests:    %d", m.Requests)
	t.Logf("Duration:    %s", m.Duration)
	t.Logf("Rate:        %.2f req/s", m.Rate)
	t.Logf("Throughput:  %.2f req/s", m.Throughput)
	t.Logf("Success:     %.2f%%", m.Success*100)
	t.Logf("Latency p50: %s", m.Latencies.P50)
	t.Logf("Latency p95: %s", m.Latencies.P95)
	t.Logf("Latency p99: %s", m.Latencies.P99)
	t.Logf("Latency max: %s", m.Latencies.Max)
	t.Logf("Status:      %v", m.StatusCodes)
	if len(m.Errors) > 0 {
		t.Logf("Errors:      %v", m.Errors)
	}
}

func assertNoServerErrors(t *testing.T, m *vegeta.Metrics) {
	t.Helper()
	require.Empty(t, m.Errors, "zero transport errors")
	for code := range m.StatusCodes {
		require.NotContains(t, []string{"500", "502", "503", "504"}, code, "zero 5xx")
	}
}

func startPoolMonitor(t *testing.T, pool *pgxpool.Pool, stop <-chan struct{}) {
	t.Helper()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s := pool.Stat()
				t.Logf("[POOL] total=%d acquired=%d idle=%d constructing=%d empty_acquires=%d wait_time=%s",
					s.TotalConns(), s.AcquiredConns(), s.IdleConns(),
					s.ConstructingConns(), s.EmptyAcquireCount(), s.AcquireDuration())
			}
		}
	}()
}

func setupStackActor(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx,
		"postgres:18-alpine",
		tcpostgres.WithDatabase("wallets"),
		tcpostgres.WithUsername("wallet"),
		tcpostgres.WithPassword("wallet"),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithCmd("postgres", "-c", "max_connections=300"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	pool := buildPool(t, ctx, container)
	applySchema(t, ctx, pool)

	ledgerRepo := postgres.NewLedgerRepository(pool)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	registry := actor.NewRegistry(ledgerRepo, log)
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = registry.Shutdown(shutdownCtx)
	})

	service := application.NewWalletActorService(registry)
	handler := transporthttp.NewHandler(service)
	router, err := transporthttp.NewRouter(handler, log, 10*time.Second)
	require.NoError(t, err)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv, pool
}

func buildIdempotentTarget(baseURL string, walletID uuid.UUID, op string, amount int64, key uuid.UUID) vegeta.Target {
	body, _ := json.Marshal(map[string]any{
		"walletId":      walletID,
		"operationType": op,
		"amount":        amount,
	})
	return vegeta.Target{
		Method: http.MethodPost,
		URL:    baseURL + "/api/v1/wallet",
		Body:   body,
		Header: http.Header{
			"Content-Type":    []string{"application/json"},
			"Idempotency-Key": []string{key.String()},
		},
	}
}
