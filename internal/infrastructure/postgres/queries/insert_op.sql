INSERT INTO operations_log (idempotency_key, wallet_id, operation_type, amount, resulting_balance)
VALUES ($1, $2, $3, $4, $5);