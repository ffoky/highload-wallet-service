SELECT resulting_balance
FROM operations_log
WHERE idempotency_key = $1;