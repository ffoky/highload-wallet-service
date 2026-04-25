WITH existing AS (
    SELECT id FROM wallets WHERE id = $2
),
     updated AS (
         UPDATE wallets
             SET balance = balance - $1, updated_at = now()
             WHERE id = $2 AND balance >= $1
             RETURNING balance
     )
SELECT
    (SELECT id FROM existing) IS NOT NULL AS exists,
    (SELECT balance FROM updated) AS new_balance;