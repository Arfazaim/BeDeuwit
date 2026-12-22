-- name: CreateRefreshToken :one
INSERT INTO refresh_tokens (
  id,
  user_id,
  token_hash,
  family_id,
  expires_at,
  user_agent,
  created_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7
)
RETURNING id, user_id, token_hash, family_id, expires_at, revoked_at, user_agent, created_at;

-- name: GetRefreshTokenByHashForUpdate :one
SELECT id, user_id, token_hash, family_id, expires_at, revoked_at, user_agent, created_at
FROM refresh_tokens
WHERE token_hash = $1
FOR UPDATE;

-- name: RevokeRefreshTokenByID :exec
UPDATE refresh_tokens
SET revoked_at = $2
WHERE id = $1
  AND revoked_at IS NULL;

-- name: RevokeRefreshTokenFamily :exec
UPDATE refresh_tokens
SET revoked_at = $2
WHERE family_id = $1
  AND revoked_at IS NULL;

-- name: RevokeFamilyByTokenHashForUser :exec
UPDATE refresh_tokens
SET revoked_at = sqlc.arg(revoked_at)
WHERE refresh_tokens.user_id = sqlc.arg(user_id)
  AND refresh_tokens.family_id = (
    SELECT rt.family_id
    FROM refresh_tokens AS rt
    WHERE rt.token_hash = sqlc.arg(token_hash)
      AND rt.user_id = sqlc.arg(user_id)
  )
  AND refresh_tokens.revoked_at IS NULL;

-- name: RevokeAllUserRefreshTokens :exec
UPDATE refresh_tokens
SET revoked_at = $2
WHERE user_id = $1
  AND revoked_at IS NULL;

-- name: DeleteExpiredRefreshTokens :execrows
DELETE FROM refresh_tokens
WHERE expires_at <= sqlc.arg(now_utc)
   OR (revoked_at IS NOT NULL AND revoked_at <= sqlc.arg(revoked_before));
