-- +goose Up
-- +goose StatementBegin
CREATE TABLE ledger_entries (
                                id              BIGSERIAL   PRIMARY KEY,
                                wallet_id       UUID        NOT NULL REFERENCES wallets(id),
                                amount          BIGINT      NOT NULL,
                                operation_type  TEXT        NOT NULL,
                                idempotency_key UUID        NOT NULL UNIQUE,
                                created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ledger_entries_wallet_id ON ledger_entries(wallet_id, id); -- составной индекс
-- я знаю что просто для pk postgres сам создаёт индекс
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE ledger_entries;
-- +goose StatementEnd