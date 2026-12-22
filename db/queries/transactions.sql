-- name: CreateTransaction :one
INSERT INTO transactions (
  id,
  user_id,
  account_id,
  category_id,
  type,
  amount,
  occurred_at,
  merchant,
  note,
  source,
  receipt_id,
  transfer_id,
  idempotency_key,
  created_at,
  updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15
)
RETURNING id, user_id, account_id, category_id, type, amount, occurred_at,
          merchant, note, source, receipt_id, transfer_id, idempotency_key,
          created_at, updated_at, deleted_at;

-- name: GetTransactionByID :one
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE id = $1
  AND user_id = $2
  AND deleted_at IS NULL;

-- name: GetTransactionByIDForUpdate :one
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE id = $1
  AND user_id = $2
  AND deleted_at IS NULL
FOR UPDATE;

-- name: GetTransactionByIdempotencyKey :one
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE user_id = $1
  AND idempotency_key = $2;

-- name: ListTransactionsByTransferIDForUpdate :many
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE user_id = $1
  AND transfer_id = $2
  AND deleted_at IS NULL
ORDER BY type DESC, id ASC
FOR UPDATE;

-- name: ListTransactionsByTransferID :many
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE user_id = $1
  AND transfer_id = $2
  AND deleted_at IS NULL
ORDER BY type DESC, id ASC;

-- name: ListTransactions :many
SELECT id, user_id, account_id, category_id, type, amount, occurred_at,
       merchant, note, source, receipt_id, transfer_id, idempotency_key,
       created_at, updated_at, deleted_at
FROM transactions
WHERE user_id = sqlc.arg(user_id)
  AND deleted_at IS NULL
  AND (sqlc.narg(account_id)::uuid IS NULL OR account_id = sqlc.narg(account_id))
  AND (sqlc.narg(category_id)::uuid IS NULL OR category_id = sqlc.narg(category_id))
  AND (sqlc.narg(tx_type)::text IS NULL OR type = sqlc.narg(tx_type))
  AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR occurred_at >= sqlc.narg(occurred_from))
  AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR occurred_at <= sqlc.narg(occurred_to))
  AND (
    sqlc.narg(search_pattern)::text IS NULL
    OR COALESCE(merchant, '') ILIKE sqlc.narg(search_pattern) ESCAPE '\'
    OR COALESCE(note, '') ILIKE sqlc.narg(search_pattern) ESCAPE '\'
  )
  AND (
    sqlc.narg(cursor_occurred_at)::timestamptz IS NULL
    OR (occurred_at, id) < (sqlc.narg(cursor_occurred_at)::timestamptz, sqlc.narg(cursor_id)::uuid)
  )
ORDER BY occurred_at DESC, id DESC
LIMIT sqlc.arg(page_limit);

-- name: UpdateTransaction :one
UPDATE transactions
SET account_id = sqlc.arg(account_id),
    category_id = sqlc.arg(category_id),
    type = sqlc.arg(tx_type),
    amount = sqlc.arg(amount),
    occurred_at = sqlc.arg(occurred_at),
    merchant = sqlc.arg(merchant),
    note = sqlc.arg(note),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
  AND deleted_at IS NULL
RETURNING id, user_id, account_id, category_id, type, amount, occurred_at,
          merchant, note, source, receipt_id, transfer_id, idempotency_key,
          created_at, updated_at, deleted_at;

-- name: SoftDeleteTransaction :execrows
UPDATE transactions
SET deleted_at = sqlc.arg(deleted_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
  AND deleted_at IS NULL;

-- name: DeleteTransactionsByUser :execrows
DELETE FROM transactions
WHERE user_id = $1;
