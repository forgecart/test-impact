-- name: GetLegacy :one
SELECT id FROM legacy WHERE id = $1;
