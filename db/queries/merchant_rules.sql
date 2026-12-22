-- name: GetMerchantRuleByPattern :one
SELECT id, user_id, merchant_pattern, category_id, hit_count, updated_at
FROM merchant_rules
WHERE user_id = $1
  AND merchant_pattern = $2;

-- name: ListMerchantRulesByUser :many
SELECT id, user_id, merchant_pattern, category_id, hit_count, updated_at
FROM merchant_rules
WHERE user_id = $1
ORDER BY hit_count DESC, updated_at DESC
LIMIT 200;

-- name: UpsertMerchantRule :one
INSERT INTO merchant_rules (
  id,
  user_id,
  merchant_pattern,
  category_id,
  hit_count,
  updated_at
) VALUES (
  $1, $2, $3, $4, 1, $5
)
ON CONFLICT (user_id, merchant_pattern) DO UPDATE
SET category_id = EXCLUDED.category_id,
    hit_count = merchant_rules.hit_count + 1,
    updated_at = EXCLUDED.updated_at
RETURNING id, user_id, merchant_pattern, category_id, hit_count, updated_at;

-- name: DeleteMerchantRulesByUser :execrows
DELETE FROM merchant_rules
WHERE user_id = $1;
