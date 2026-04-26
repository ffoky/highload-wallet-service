INSERT INTO wallets (id, balance, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (id) DO UPDATE
    SET balance = EXCLUDED.balance,
        updated_at = now();