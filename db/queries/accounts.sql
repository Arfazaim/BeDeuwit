-- name: CreateAccount :one
INSERT INTO accounts (
  id,
  user_id,
  name,
  type,
  currency,
  opening_balance,
  balance,
  is_archived,
  created_at,
  updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at;

-- name: ListAccountsByUser :many
SELECT id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at
FROM accounts
WHERE user_id = sqlc.arg(user_id)
  AND (sqlc.arg(include_archived)::boolean OR NOT is_archived)
ORDER BY is_archived ASC, created_at ASC, id ASC;

-- name: GetAccountByID :one
SELECT id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at
FROM accounts
WHERE id = $1
  AND user_id = $2;

-- name: UpdateAccount :one
UPDATE accounts
SET name = sqlc.arg(name),
    type = sqlc.arg(account_type),
    is_archived = sqlc.arg(is_archived),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
RETURNING id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at;

-- name: ArchiveAccount :one
UPDATE accounts
SET is_archived = true,
    updated_at = $3
WHERE id = $1
  AND user_id = $2
RETURNING id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at;
