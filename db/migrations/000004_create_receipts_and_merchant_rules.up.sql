CREATE TABLE receipts (
  id            UUID PRIMARY KEY,
  user_id       UUID NOT NULL REFERENCES users(id),
  storage_key   TEXT NOT NULL,
  image_sha256  TEXT NOT NULL,
  mime_type     TEXT NOT NULL,
  size_bytes    BIGINT NOT NULL CHECK (size_bytes > 0),
  status        TEXT NOT NULL CHECK (status IN ('processing','processed','failed','confirmed','expired')),
  extractor     TEXT,
  raw_text      TEXT,
  parsed        JSONB,
  error_message TEXT,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at    TIMESTAMPTZ
);

CREATE INDEX receipts_user_sha_idx ON receipts (user_id, image_sha256);
CREATE INDEX receipts_expires_at_idx ON receipts (expires_at) WHERE status NOT IN ('confirmed', 'expired');

CREATE TABLE merchant_rules (
  id               UUID PRIMARY KEY,
  user_id          UUID NOT NULL REFERENCES users(id),
  merchant_pattern TEXT NOT NULL,
  category_id      UUID NOT NULL REFERENCES categories(id),
  hit_count        INT  NOT NULL DEFAULT 1,
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, merchant_pattern)
);

CREATE INDEX merchant_rules_category_id_idx ON merchant_rules (category_id);

ALTER TABLE transactions
  ADD CONSTRAINT transactions_receipt_id_fkey
  FOREIGN KEY (receipt_id) REFERENCES receipts(id);

CREATE UNIQUE INDEX transactions_receipt_id_idx
  ON transactions (receipt_id)
  WHERE receipt_id IS NOT NULL AND deleted_at IS NULL;
