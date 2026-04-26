//go:build load

package load_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	vegeta "github.com/tsenart/vegeta/v12/lib"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	rate     = 100
	duration = 30 * time.Second
	amount   = 10
)

//go:embed testdata/update.sql
var updateQuery string

//go:embed testdata/select.sql
var selectQuery string

func TestLoad_SingleWallet_SustainableRate(t *testing.T) {

	srv, pool := setupStack(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	target := buildTarget(srv.URL, walletID, "DEPOSIT", amount)
	metrics := runAttack(t,
		vegeta.NewStaticTargeter(target),
		rate, duration, "single-100rps",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(200),
		vegeta.MaxWorkers(200),
	)

	reportMetrics(t, "SINGLE WALLET 100 RPS", &metrics)
	assertNoServerErrors(t, &metrics)
	require.GreaterOrEqual(t, metrics.Success, 0.999)

	successCount := int64(metrics.StatusCodes["200"])
	require.Equal(t, successCount*amount, fetchBalance(t, srv.URL, walletID))
}

func TestLoad_SingleWallet_OverloadCeiling(t *testing.T) {
	const (
		rate     = 1000
		duration = 30 * time.Second
		amount   = 1
	)

	srv, pool := setupStack(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	target := buildTarget(srv.URL, walletID, "DEPOSIT", amount)
	metrics := runAttack(t,
		vegeta.NewStaticTargeter(target),
		rate, duration, "single-1k",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(500),
		vegeta.MaxWorkers(2000),
	)

	reportMetrics(t, "SINGLE WALLET 1000 RPS (overload)", &metrics)

	successCount := int64(metrics.StatusCodes["200"])
	actualBalance := fetchBalance(t, srv.URL, walletID)

	t.Logf("single-row ceiling: %.0f RPS", float64(successCount)/duration.Seconds())
	t.Logf("note: without Idempotency-Key, retries under overload may cause balance > successCount*amount")
	t.Logf("balance: actual=%d, success_count=%d", actualBalance, successCount)
}

func TestLoad_BareMetal_PostgresUpdate(t *testing.T) {
	const (
		concurrency = 50
		totalOps    = 5000
	)

	_, pool := setupStack(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	latencies, total, errCount := runConcurrentUpdates(t, pool, walletID, concurrency, totalOps)

	p99 := percentile(latencies, 0.99)
	var sum, maxL time.Duration
	for _, l := range latencies {
		sum += l
		if l > maxL {
			maxL = l
		}
	}

	t.Logf("=== BARE-METAL POSTGRES (no HTTP) ===")
	t.Logf("Operations:  %d", len(latencies))
	t.Logf("Concurrency: %d goroutines", concurrency)
	t.Logf("Total time:  %s", total)
	t.Logf("Throughput:  %.2f ops/sec", float64(len(latencies))/total.Seconds())
	t.Logf("Avg latency: %s", sum/time.Duration(len(latencies)))
	t.Logf("P99 latency: %s", p99)
	t.Logf("Max latency: %s", maxL)
	t.Logf("Errors:      %d", errCount)

	var finalBalance int64
	_ = pool.QueryRow(context.Background(),
		selectQuery, walletID).Scan(&finalBalance)
	require.Equal(t, int64(len(latencies)-int(errCount)), finalBalance)
}

func TestLoad_DistributedWallets_1000RPS(t *testing.T) {
	const (
		rate     = 1000
		duration = 30 * time.Second
		wallets  = 100
		amount   = 10
	)

	srv, pool := setupStack(t)

	walletIDs := make([]uuid.UUID, wallets)
	for i := range walletIDs {
		walletIDs[i] = uuid.New()
		seedWallet(t, pool, walletIDs[i], 1_000_000)
	}

	targeter := buildDistributedTargeter(srv.URL, walletIDs, amount)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	metrics := runAttack(t,
		targeter,
		rate, duration, "distributed",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(2000),
		vegeta.MaxWorkers(3000),
	)

	reportMetrics(t, "DISTRIBUTED 1000 RPS (100 wallets)", &metrics)
	assertNoServerErrors(t, &metrics)
	require.GreaterOrEqual(t, metrics.Success, 0.99)

	t.Logf("p50=%s p99=%s success=%.2f%%",
		metrics.Latencies.P50, metrics.Latencies.P99, metrics.Success*100)
}

func TestLoad_IdempotencyKey_NoDuplication(t *testing.T) {
	const (
		rate     = 200
		duration = 15 * time.Second
		amount   = 1
	)

	srv, pool := setupStack(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	idempotencyKey := uuid.New()
	target := buildIdempotentTarget(srv.URL, walletID, "DEPOSIT", amount, idempotencyKey)

	metrics := runAttack(t,
		vegeta.NewStaticTargeter(target),
		rate, duration, "idempotent-same-key",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(200),
		vegeta.MaxWorkers(500),
	)

	reportMetrics(t, "IDEMPOTENCY: same key 200 RPS", &metrics)

	actualBalance := fetchBalance(t, srv.URL, walletID)

	require.Equal(t, int64(amount), actualBalance,
		"with same Idempotency-Key, balance must equal exactly one operation regardless of retry count")

	t.Logf("sent %d requests with same key, balance=%d (expected=%d)",
		metrics.Requests, actualBalance, amount)
}

func runConcurrentUpdates(
	t *testing.T,
	pool *pgxpool.Pool,
	walletID uuid.UUID,
	concurrency, totalOps int,
) (latencies []time.Duration, total time.Duration, errCount int64) {
	t.Helper()

	ch := make(chan time.Duration, totalOps)
	var errs atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < totalOps/concurrency; j++ {
				t0 := time.Now()
				_, err := pool.Exec(context.Background(), updateQuery, walletID)
				ch <- time.Since(t0)
				if err != nil {
					errs.Add(1)
				}
			}
		}()
	}

	t0 := time.Now()
	close(start)
	wg.Wait()
	close(ch)
	total = time.Since(t0)

	for l := range ch {
		latencies = append(latencies, l)
	}
	return latencies, total, errs.Load()
}

func buildDistributedTargeter(baseURL string, walletIDs []uuid.UUID, amount int64) vegeta.Targeter {
	bodies := make([][]byte, len(walletIDs))
	for i, id := range walletIDs {
		target := buildTarget(baseURL, id, "DEPOSIT", amount)
		bodies[i] = target.Body
	}

	counter := atomic.Int64{}
	return func(tgt *vegeta.Target) error {
		i := counter.Add(1) % int64(len(walletIDs))
		tgt.Method = "POST"
		tgt.URL = baseURL + "/api/v1/wallet"
		tgt.Body = bodies[i]
		tgt.Header = map[string][]string{"Content-Type": {"application/json"}}
		return nil
	}
}

func percentile(durations []time.Duration, p float64) time.Duration {
	if len(durations) == 0 {
		return 0
	}
	sorted := make([]time.Duration, len(durations))
	copy(sorted, durations)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[int(float64(len(sorted))*p)]
}

func TestLoad_Actor_SingleWallet_1000RPS(t *testing.T) {
	const (
		rate     = 1000
		duration = 30 * time.Second
		amount   = 1
	)

	srv, pool := setupStackActor(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	idempotencyKey := uuid.New()
	target := buildIdempotentTarget(srv.URL, walletID, "DEPOSIT", amount, idempotencyKey)

	metrics := runAttack(t,
		vegeta.NewStaticTargeter(target),
		rate, duration, "actor-single-1k",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(500),
		vegeta.MaxWorkers(2000),
	)

	reportMetrics(t, "ACTOR SINGLE WALLET 1000 RPS (same idempotency key)", &metrics)

	actualBalance := fetchBalance(t, srv.URL, walletID)
	require.Equal(t, int64(amount), actualBalance,
		"with same Idempotency-Key all retries must be deduplicated — balance must equal exactly one deposit")

	t.Logf("sent %d requests, balance=%d (dedup working: all retries collapsed to one)",
		metrics.Requests, actualBalance)
}

func TestLoad_Actor_SingleWallet_UniqueKeys_1000RPS(t *testing.T) {
	const (
		rate     = 1000
		duration = 30 * time.Second
		amount   = 1
	)

	srv, pool := setupStackActor(t)
	walletID := uuid.New()
	seedWallet(t, pool, walletID, 0)

	stop := make(chan struct{})
	startPoolMonitor(t, pool, stop)
	defer close(stop)

	targeter := func(tgt *vegeta.Target) error {
		body, _ := json.Marshal(map[string]any{
			"walletId":      walletID,
			"operationType": "DEPOSIT",
			"amount":        amount,
		})
		tgt.Method = http.MethodPost
		tgt.URL = srv.URL + "/api/v1/wallet"
		tgt.Body = body
		tgt.Header = http.Header{
			"Content-Type":    []string{"application/json"},
			"Idempotency-Key": []string{uuid.New().String()},
		}
		return nil
	}

	metrics := runAttack(t,
		targeter,
		rate, duration, "actor-single-unique-keys",
		vegeta.Timeout(10*time.Second),
		vegeta.Connections(500),
		vegeta.MaxWorkers(2000),
	)

	reportMetrics(t, "ACTOR SINGLE WALLET 1000 RPS (unique keys)", &metrics)

	assertNoServerErrors(t, &metrics)
	require.GreaterOrEqual(t, metrics.Success, 0.99)

	successCount := int64(metrics.StatusCodes["200"])
	actualBalance := fetchBalance(t, srv.URL, walletID)
	require.Equal(t, successCount*amount, actualBalance,
		"each unique key = unique operation, balance must match success count")

	t.Logf("actor throughput: %.0f RPS, p50=%s p99=%s",
		metrics.Rate, metrics.Latencies.P50, metrics.Latencies.P99)
}

func TestLoad_Actor_vs_Default_Comparison(t *testing.T) {
	const (
		rate     = 300
		duration = 15 * time.Second
		amount   = 1
	)

	t.Run("default", func(t *testing.T) {
		srv, pool := setupStack(t)
		walletID := uuid.New()
		seedWallet(t, pool, walletID, 0)

		target := buildTarget(srv.URL, walletID, "DEPOSIT", amount)
		metrics := runAttack(t,
			vegeta.NewStaticTargeter(target),
			rate, duration, "default",
			vegeta.Timeout(10*time.Second),
			vegeta.Connections(200),
			vegeta.MaxWorkers(500),
		)
		reportMetrics(t, "DEFAULT 300 RPS single wallet", &metrics)
	})

	t.Run("actor", func(t *testing.T) {
		srv, pool := setupStackActor(t)
		walletID := uuid.New()
		seedWallet(t, pool, walletID, 0)

		targeter := func(tgt *vegeta.Target) error {
			body, _ := json.Marshal(map[string]any{
				"walletId":      walletID,
				"operationType": "DEPOSIT",
				"amount":        amount,
			})
			tgt.Method = http.MethodPost
			tgt.URL = srv.URL + "/api/v1/wallet"
			tgt.Body = body
			tgt.Header = http.Header{
				"Content-Type":    []string{"application/json"},
				"Idempotency-Key": []string{uuid.New().String()},
			}
			return nil
		}

		metrics := runAttack(t,
			targeter,
			rate, duration, "actor",
			vegeta.Timeout(10*time.Second),
			vegeta.Connections(200),
			vegeta.MaxWorkers(500),
		)
		reportMetrics(t, "ACTOR 300 RPS single wallet", &metrics)
	})
}
