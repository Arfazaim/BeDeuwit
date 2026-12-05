CREATE TABLE transactions (
  id              UUID PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id),
  account_id      UUID NOT NULL REFERENCES accounts(id),
  category_id     UUID REFERENCES categories(id),
  type            TEXT NOT NULL CHECK (type IN ('income','expense','transfer_in','transfer_out')),
  amount          NUMERIC(18,2) NOT NULL CHECK (amount > 0),
  occurred_at     TIMESTAMPTZ NOT NULL,
  merchant        TEXT,
  note            TEXT,
  source          TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','share','camera')),
  receipt_id      UUID,
  transfer_id     UUID,
  idempotency_key TEXT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at      TIMESTAMPTZ
);

CREATE INDEX transactions_user_time_idx
  ON transactions (user_id, occurred_at DESC, id DESC)
  WHERE deleted_at IS NULL;

CREATE INDEX transactions_account_time_idx
  ON transactions (account_id, occurred_at DESC, id DESC)
  WHERE deleted_at IS NULL;

CREATE INDEX transactions_category_id_idx
  ON transactions (category_id)
  WHERE category_id IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX transactions_transfer_id_idx
  ON transactions (user_id, transfer_id)
  WHERE transfer_id IS NOT NULL AND deleted_at IS NULL;

CREATE UNIQUE INDEX transactions_idem_idx
  ON transactions (user_id, idempotency_key)
  WHERE idempotency_key IS NOT NULL;
