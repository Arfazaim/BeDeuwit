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

-- name: GetAccountByIDForUpdate :one
SELECT id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at
FROM accounts
WHERE id = $1
  AND user_id = $2
FOR UPDATE;

-- name: UpdateAccount :one
UPDATE accounts
SET name = sqlc.arg(name),
    type = sqlc.arg(account_type),
    is_archived = sqlc.arg(is_archived),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
RETURNING id, user_id, name, type, currency, opening_balance, balance, is_archived, created_at, updated_at;

-- name: UpdateAccountBalance :one
UPDATE accounts
SET balance = sqlc.arg(balance),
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

-- name: DeleteAccountsByUser :execrows
DELETE FROM accounts
WHERE user_id = $1;

-- name: ReconcileAccountBalance :one
SELECT
  a.balance AS stored_balance,
  (a.opening_balance + COALESCE(
    SUM(
      CASE
        WHEN t.type IN ('income', 'transfer_in') THEN t.amount
        WHEN t.type IN ('expense', 'transfer_out') THEN -t.amount
        ELSE 0
      END
    ),
    0
  ))::numeric(18,2) AS expected_balance
FROM accounts AS a
LEFT JOIN transactions AS t
  ON t.account_id = a.id
 AND t.user_id = a.user_id
 AND t.deleted_at IS NULL
WHERE a.id = $1
  AND a.user_id = $2
GROUP BY a.id, a.balance, a.opening_balance;
