package actor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"wallet/internal/application"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"wallet/internal/domain"
)

const (
	evictTimeout  = 10 * time.Minute
	evictInterval = 1 * time.Minute
)

// actorEntry обёртка вокруг actor
// хранит время последнего использования
type actorEntry struct {
	actor    *WalletActor
	mu       sync.Mutex
	lastUsed time.Time
}

func (e *actorEntry) markUsed() {
	e.mu.Lock()
	e.lastUsed = time.Now()
	e.mu.Unlock()
}

func (e *actorEntry) isIdleSince(cutoff time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastUsed.Before(cutoff)
}

// Registry - список всех живых акторов
// с "TTL cache" акторов, если actor не использовался удаляем
type Registry struct {
	actors  sync.Map
	flusher application.LedgerFlusher
	log     *slog.Logger

	stopCh chan struct{}
	wg     sync.WaitGroup
	sf     singleflight.Group
}

func NewRegistry(flusher application.LedgerFlusher, log *slog.Logger) *Registry {
	r := &Registry{
		flusher: flusher,
		log:     log,
		stopCh:  make(chan struct{}),
	}
	r.wg.Add(1)
	go r.evictLoop()
	return r
}

func (r *Registry) Perform(
	ctx context.Context,
	walletID uuid.UUID,
	op domain.OperationType,
	amount int64,
	idempotencyKey uuid.UUID,
) (int64, error) {
	entry, err := r.getOrCreate(ctx, walletID)
	if err != nil {
		return 0, fmt.Errorf("get or create:%w", err)
	}
	entry.markUsed()
	return entry.actor.ExecOperation(ctx, op, amount, idempotencyKey)
}

func (r *Registry) GetBalance(ctx context.Context, walletID uuid.UUID) (int64, error) {
	if v, ok := r.actors.Load(walletID); ok {
		entry, ok2 := toEntry(v)
		if !ok2 {
			return 0, errors.New("invalid actor entry type")
		}
		entry.markUsed()
		return entry.actor.Balance(), nil
	}

	balance, exists, err := r.flusher.LoadBalance(ctx, walletID)
	if err != nil {
		return 0, fmt.Errorf("load balance: %w", err)
	}
	if !exists {
		return 0, domain.ErrWalletNotFound
	}
	return balance, nil
}

func (r *Registry) Shutdown(ctx context.Context) error {
	close(r.stopCh)

	r.actors.Range(func(_, v any) bool {
		entry, ok := toEntry(v)
		if !ok {
			return true
		}
		entry.actor.Stop()
		return true
	})

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("context: %w", ctx.Err())
	}
}

// getOrCreate проверяет есть ли actor
// если его нет создаёт используея singleflight
// для единственного создания actor одной горутиной
func (r *Registry) getOrCreate(ctx context.Context, walletID uuid.UUID) (*actorEntry, error) {
	if v, ok := r.actors.Load(walletID); ok {
		entry, ok2 := toEntry(v)
		if !ok2 {
			return nil, errors.New("invalid actor entry type")
		}
		return entry, nil
	}

	v, err, _ := r.sf.Do(walletID.String(), func() (any, error) {
		if v, ok := r.actors.Load(walletID); ok {
			return v, nil
		}

		balance, exists, err := r.flusher.LoadBalance(ctx, walletID)
		if err != nil {
			return nil, fmt.Errorf("load balance: %w", err)
		}
		if !exists {
			return nil, domain.ErrWalletNotFound
		}

		a := NewWalletActor(walletID, balance, r.flusher, r.log)
		entry := &actorEntry{
			actor:    a,
			lastUsed: time.Now(),
		}
		r.actors.Store(walletID, entry)

		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			a.Run(r.stopCh)
		}()

		return entry, nil
	})

	if err != nil {
		return nil, fmt.Errorf("upsert wallet: %w", err)
	}

	entry, ok := toEntry(v)
	if !ok {
		return nil, errors.New("invalid actor entry type")
	}
	return entry, nil
}

func (r *Registry) evictLoop() {
	defer r.wg.Done()
	ticker := time.NewTicker(evictInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stopCh:
			return
		case <-ticker.C:
			r.evict()
		}
	}
}

// evict удаляет долго не используемые actor
func (r *Registry) evict() {
	cutoff := time.Now().Add(-evictTimeout)

	var toEvict []struct {
		key   any
		entry *actorEntry
	}

	r.actors.Range(func(k, v any) bool {
		entry, ok := toEntry(v)
		if !ok {
			r.actors.Delete(k)
			return true
		}
		if entry.isIdleSince(cutoff) {
			toEvict = append(toEvict, struct {
				key   any
				entry *actorEntry
			}{k, entry})
		}
		return true
	})

	for _, item := range toEvict {
		r.actors.Delete(item.key)
		item.entry.actor.Stop()
		<-item.entry.actor.Done()
	}
}

func toEntry(v any) (*actorEntry, bool) {
	e, ok := v.(*actorEntry)
	return e, ok
}
