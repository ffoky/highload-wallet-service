-- +goose Up
-- +goose StatementBegin
CREATE TABLE operations_log (
                                idempotency_key  UUID        PRIMARY KEY,
                                wallet_id        UUID        NOT NULL REFERENCES wallets(id),
                                operation_type   TEXT        NOT NULL,
                                amount           BIGINT      NOT NULL,
                                resulting_balance BIGINT     NOT NULL,
                                created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_operations_log_wallet_id ON operations_log(wallet_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE operations_log;
-- +goose StatementEnd