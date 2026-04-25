-- +goose Up
-- +goose StatementBegin
CREATE TABLE wallets (
                         id         UUID        PRIMARY KEY,
                         balance    BIGINT      NOT NULL DEFAULT 0,
                         created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
                         updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

                         CONSTRAINT wallets_balance_non_negative CHECK (balance >= 0)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE wallets;
-- +goose StatementEnd