CREATE TABLE wallets (
                         id         UUID        PRIMARY KEY,
                         balance    BIGINT      NOT NULL DEFAULT 0,
                         created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
                         updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

                         CONSTRAINT wallets_balance_non_negative CHECK (balance >= 0)
);

CREATE TABLE operations_log (
                                idempotency_key   UUID        PRIMARY KEY,
                                wallet_id         UUID        NOT NULL REFERENCES wallets(id),
                                operation_type    TEXT        NOT NULL,
                                amount            BIGINT      NOT NULL,
                                resulting_balance BIGINT      NOT NULL,
                                created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE ledger_entries (
                                id              BIGSERIAL   PRIMARY KEY,
                                wallet_id       UUID        NOT NULL REFERENCES wallets(id),
                                amount          BIGINT      NOT NULL,
                                operation_type  TEXT        NOT NULL,
                                idempotency_key UUID        NOT NULL UNIQUE,
                                created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ledger_entries_wallet_id ON ledger_entries(wallet_id, id);

CREATE INDEX idx_operations_log_wallet_id ON operations_log(wallet_id, created_at DESC);