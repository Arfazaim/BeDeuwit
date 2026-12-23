-- name: CreateUser :one
INSERT INTO users (
  id,
  email,
  password_hash,
  name,
  created_at,
  updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6
)
RETURNING id, email, password_hash, name, created_at, updated_at, deleted_at;

-- name: GetUserByEmail :one
SELECT id, email, password_hash, name, created_at, updated_at, deleted_at
FROM users
WHERE email = $1
  AND deleted_at IS NULL;

-- name: GetUserByID :one
SELECT id, email, password_hash, name, created_at, updated_at, deleted_at
FROM users
WHERE id = $1
  AND deleted_at IS NULL;

-- name: UpdateUserName :one
UPDATE users
SET name = sqlc.arg(name),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND deleted_at IS NULL
RETURNING id, email, password_hash, name, created_at, updated_at, deleted_at;

-- name: UpdateUserPasswordHash :execrows
UPDATE users
SET password_hash = sqlc.arg(password_hash),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND deleted_at IS NULL;

-- name: DeleteUserByID :execrows
DELETE FROM users
WHERE id = $1;
