-- name: CreateReceipt :one
INSERT INTO receipts (
  id,
  user_id,
  storage_key,
  image_sha256,
  mime_type,
  size_bytes,
  status,
  extractor,
  raw_text,
  parsed,
  error_message,
  created_at,
  expires_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
)
RETURNING id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
          extractor, raw_text, parsed, error_message, created_at, expires_at;

-- name: GetReceiptByID :one
SELECT id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
       extractor, raw_text, parsed, error_message, created_at, expires_at
FROM receipts
WHERE id = $1
  AND user_id = $2;

-- name: GetReceiptByIDForUpdate :one
SELECT id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
       extractor, raw_text, parsed, error_message, created_at, expires_at
FROM receipts
WHERE id = $1
  AND user_id = $2
FOR UPDATE;

-- name: GetActiveReceiptBySHA256 :one
SELECT id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
       extractor, raw_text, parsed, error_message, created_at, expires_at
FROM receipts
WHERE user_id = sqlc.arg(user_id)
  AND image_sha256 = sqlc.arg(image_sha256)
  AND status IN ('processed', 'confirmed')
  AND (expires_at IS NULL OR expires_at > sqlc.arg(now_utc))
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateReceiptStatus :one
UPDATE receipts
SET status = $3
WHERE id = $1
  AND user_id = $2
RETURNING id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
          extractor, raw_text, parsed, error_message, created_at, expires_at;

-- name: ListExpiredReceipts :many
SELECT id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
       extractor, raw_text, parsed, error_message, created_at, expires_at
FROM receipts
WHERE status NOT IN ('confirmed', 'expired')
  AND expires_at IS NOT NULL
  AND expires_at <= sqlc.arg(now_utc)
ORDER BY expires_at ASC
LIMIT sqlc.arg(batch_limit);

-- name: ExpireReceipt :one
UPDATE receipts
SET status = 'expired'
WHERE id = $1
  AND user_id = $2
  AND status NOT IN ('confirmed', 'expired')
  AND expires_at IS NOT NULL
  AND expires_at <= sqlc.arg(now_utc)
RETURNING id, user_id, storage_key, image_sha256, mime_type, size_bytes, status,
          extractor, raw_text, parsed, error_message, created_at, expires_at;

-- name: DeleteReceiptsByUser :many
DELETE FROM receipts
WHERE user_id = $1
RETURNING storage_key;
