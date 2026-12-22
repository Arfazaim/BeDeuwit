-- name: ListCategoriesForUser :many
SELECT id, user_id, name, type, icon, color, created_at, updated_at
FROM categories
WHERE (user_id IS NULL OR user_id = sqlc.arg(user_id))
  AND (sqlc.narg(category_type)::text IS NULL OR type = sqlc.narg(category_type))
ORDER BY (user_id IS NOT NULL) ASC, type ASC, name ASC, id ASC;

-- name: GetCategoryByID :one
SELECT id, user_id, name, type, icon, color, created_at, updated_at
FROM categories
WHERE id = $1;

-- name: CreateCategory :one
INSERT INTO categories (
  id,
  user_id,
  name,
  type,
  icon,
  color,
  created_at,
  updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING id, user_id, name, type, icon, color, created_at, updated_at;

-- name: UpdateUserCategory :one
UPDATE categories
SET name = sqlc.arg(name),
    icon = sqlc.arg(icon),
    color = sqlc.arg(color),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
RETURNING id, user_id, name, type, icon, color, created_at, updated_at;

-- name: DeleteUserCategory :execrows
DELETE FROM categories
WHERE id = $1
  AND user_id = $2;

-- name: DeleteCategoriesByUser :execrows
DELETE FROM categories
WHERE user_id = $1;
