-- name: GetReportPeriodTotals :one
SELECT
  COALESCE(SUM(CASE WHEN t.type = 'income' THEN t.amount ELSE 0 END), 0)::numeric(18,2) AS total_income,
  COALESCE(SUM(CASE WHEN t.type = 'expense' THEN t.amount ELSE 0 END), 0)::numeric(18,2) AS total_expense,
  COUNT(t.id)::bigint AS transaction_count
FROM transactions AS t
INNER JOIN accounts AS a
  ON a.id = t.account_id
 AND a.user_id = t.user_id
WHERE t.user_id = sqlc.arg(user_id)
  AND a.currency = sqlc.arg(currency)
  AND t.deleted_at IS NULL
  AND t.type IN ('income', 'expense')
  AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR t.occurred_at >= sqlc.narg(occurred_from))
  AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR t.occurred_at <= sqlc.narg(occurred_to));

-- name: GetReportByCategory :many
SELECT
  t.category_id,
  c.name AS category_name,
  c.icon AS category_icon,
  c.color AS category_color,
  t.type,
  SUM(t.amount)::numeric(18,2) AS total,
  COUNT(t.id)::bigint AS transaction_count
FROM transactions AS t
INNER JOIN accounts AS a
  ON a.id = t.account_id
 AND a.user_id = t.user_id
LEFT JOIN categories AS c
  ON c.id = t.category_id
WHERE t.user_id = sqlc.arg(user_id)
  AND a.currency = sqlc.arg(currency)
  AND t.deleted_at IS NULL
  AND t.type IN ('income', 'expense')
  AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR t.occurred_at >= sqlc.narg(occurred_from))
  AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR t.occurred_at <= sqlc.narg(occurred_to))
GROUP BY t.category_id, c.name, c.icon, c.color, t.type
ORDER BY total DESC, c.name ASC NULLS LAST, t.type ASC;

-- name: GetReportByAccount :many
SELECT
  a.id AS account_id,
  a.name AS account_name,
  a.type AS account_type,
  a.currency,
  a.balance,
  a.is_archived,
  COALESCE(SUM(CASE WHEN t.type = 'income' THEN t.amount ELSE 0 END), 0)::numeric(18,2) AS total_income,
  COALESCE(SUM(CASE WHEN t.type = 'expense' THEN t.amount ELSE 0 END), 0)::numeric(18,2) AS total_expense,
  COUNT(t.id)::bigint AS transaction_count
FROM accounts AS a
LEFT JOIN transactions AS t
  ON t.account_id = a.id
 AND t.user_id = a.user_id
 AND t.deleted_at IS NULL
 AND t.type IN ('income', 'expense')
 AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR t.occurred_at >= sqlc.narg(occurred_from))
 AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR t.occurred_at <= sqlc.narg(occurred_to))
WHERE a.user_id = sqlc.arg(user_id)
  AND a.currency = sqlc.arg(currency)
GROUP BY a.id, a.name, a.type, a.currency, a.balance, a.is_archived, a.created_at
HAVING NOT a.is_archived OR COUNT(t.id) > 0
ORDER BY a.is_archived ASC, a.created_at ASC, a.id ASC;
