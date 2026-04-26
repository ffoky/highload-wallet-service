INSERT INTO ledger_entries (wallet_id, amount, operation_type, idempotency_key)
VALUES ($1, $2, $3, $4)
ON CONFLICT (idempotency_key) DO NOTHING;