package actor

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
	"wallet/internal/application"

	"github.com/google/uuid"
	lru "github.com/hashicorp/golang-lru/v2/expirable"

	"wallet/internal/domain"
)

const (
	inboxCapacity   = 1000
	flushBatchSize  = 100
	flushInterval   = 10 * time.Millisecond
	dedupCacheSize  = 10000
	dedupTTL        = 5 * time.Minute
	flushCtxTimeout = 5 * time.Second
)

type opResult struct {
	balance int64
	err     error
}

type writeOp struct {
	opType         domain.OperationType
	amount         int64
	idempotencyKey uuid.UUID
	response       chan opResult
}

// WalletActor выполняет операции над одним кошельком используя канал.
// Баланс хранится in memory и обновляется синхронно,
// клиент получает ответ до записи в БД, что позволяет обойти блокировку строк в БД
// Запись в БД происходит батчами через flusher.
// Mutex здесь не нужен, так как все операции выполняются в одной горутино
type WalletActor struct {
	walletID uuid.UUID
	balance  atomic.Int64

	opsQueue chan writeOp
	stop     chan struct{}
	done     chan struct{}
	flusher  application.LedgerFlusher
	log      *slog.Logger

	cache             *lru.LRU[uuid.UUID, int64]
	pendingOperations []domain.LedgerEntry
}

func NewWalletActor(
	walletID uuid.UUID,
	initialBalance int64,
	flusher application.LedgerFlusher,
	log *slog.Logger,
) *WalletActor {
	a := &WalletActor{
		walletID: walletID,
		opsQueue: make(chan writeOp, inboxCapacity),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		flusher:  flusher,
		log:      log,
		cache:    lru.NewLRU[uuid.UUID, int64](dedupCacheSize, nil, dedupTTL),
	}
	a.balance.Store(initialBalance)
	return a
}

func (a *WalletActor) Balance() int64 {
	return a.balance.Load()
}

func (a *WalletActor) ExecOperation(ctx context.Context, op domain.OperationType, amount int64, key uuid.UUID) (int64, error) {
	result := make(chan opResult, 1)
	w := writeOp{
		opType:         op,
		amount:         amount,
		idempotencyKey: key,
		response:       result,
	}

	select {
	case a.opsQueue <- w:
	case <-ctx.Done():
		return 0, fmt.Errorf("conext: %w", ctx.Err())
	case <-a.stop:
		return 0, fmt.Errorf("stop sig: %w", ErrActorStopped)
	}

	select {
	case r := <-result:
		return r.balance, r.err
	case <-ctx.Done():
		return 0, fmt.Errorf("conext: %w", ctx.Err())
	}
}

func (a *WalletActor) Run(stop <-chan struct{}) {
	defer close(a.done)

	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	for {
		select {
		case op := <-a.opsQueue:
			a.applyOperation(op)
			if len(a.pendingOperations) >= flushBatchSize {
				a.flush()
			}
		case <-ticker.C:
			a.flush()
		case <-a.stop:
			a.readFromQueueAndFlush()
			return
		case <-stop:
			a.readFromQueueAndFlush()
			return
		}
	}
}

func (a *WalletActor) Stop() {
	select {
	case <-a.stop:
	default:
		close(a.stop)
	}
}

func (a *WalletActor) Done() <-chan struct{} {
	return a.done
}

func (a *WalletActor) applyOperation(op writeOp) {
	if cached, ok := a.cache.Get(op.idempotencyKey); ok {
		op.response <- opResult{balance: cached}
		return
	}

	current := a.balance.Load()
	var newBalance int64

	switch op.opType {
	case domain.OperationDeposit:
		newBalance = current + op.amount
	case domain.OperationWithdraw:
		if current < op.amount {
			op.response <- opResult{err: domain.ErrInsufficientFunds}
			return
		}
		newBalance = current - op.amount
	default:
		op.response <- opResult{err: domain.ErrInvalidOperation}
		return
	}

	a.balance.Store(newBalance)
	a.cache.Add(op.idempotencyKey, newBalance)

	a.pendingOperations = append(a.pendingOperations, domain.LedgerEntry{
		WalletID:       a.walletID,
		Amount:         op.amount,
		OperationType:  op.opType,
		IdempotencyKey: op.idempotencyKey,
	})

	op.response <- opResult{balance: newBalance}
}

func (a *WalletActor) readFromQueueAndFlush() {
	for {
		select {
		case op := <-a.opsQueue:
			a.applyOperation(op)
		default:
			a.flush()
			return
		}
	}
}

// flush записывает накопленные записи в БД.
// При ошибке batch возвращается для повтора
func (a *WalletActor) flush() {
	if len(a.pendingOperations) == 0 {
		return
	}

	batch := a.pendingOperations
	a.pendingOperations = nil

	ctx, cancel := context.WithTimeout(context.Background(), flushCtxTimeout)
	defer cancel()

	if err := a.flusher.FlushEntries(ctx, batch, a.walletID, a.balance.Load()); err != nil {
		a.log.Error("flush failed, will retry on next tick",
			slog.String("wallet_id", a.walletID.String()),
			slog.Int("entries", len(batch)),
			slog.Any("err", err),
		)
		a.pendingOperations = append(batch, a.pendingOperations...)
		return
	}
}
