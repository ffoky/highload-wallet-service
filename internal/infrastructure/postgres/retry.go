package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	maxRetries        = 3
	baseBackoff       = 10 * time.Millisecond
	backoffFactor     = 5
	jitterDenominator = 2
)

// isRetryable проверяет только ошибки:
// 40001  конфликт при сериализации транзакций,
// 40P01  взаимная блокировка транзакций
func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "40001", "40P01":
		return true
	default:
		return false
	}
}

// withRetry это maxRetries retry with exponentialBackoff
func withRetry[T any](ctx context.Context, fn func(ctx context.Context) (T, error)) (T, error) {
	var result T
	var err error
	backoff := baseBackoff
	for attempt := range maxRetries {
		result, err = fn(ctx)
		if err == nil {
			return result, nil
		}
		if !isRetryable(err) {
			return result, err
		}
		if attempt == maxRetries-1 {
			return result, err
		}

		jitter := time.Duration(rand.Int64N(int64(backoff / jitterDenominator)))
		select {
		case <-ctx.Done():
			return result, fmt.Errorf("context: %w", ctx.Err())
		case <-time.After(backoff + jitter):
		}
		backoff *= backoffFactor
	}
	return result, err
}
