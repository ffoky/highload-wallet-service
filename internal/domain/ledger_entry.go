package domain

import "github.com/google/uuid"

// LedgerEntry  Ledger - бухгалтерская книга
// термин взят отсюда
// для описания append only DB
// https://biweekly-engineering.beehiiv.com/p/high-throughput-systems-how-to-handle-hot-rows-biweekly-engineering-episode-39-f057
// Entry - запись
type LedgerEntry struct {
	WalletID       uuid.UUID
	Amount         int64
	OperationType  OperationType
	IdempotencyKey uuid.UUID
}
