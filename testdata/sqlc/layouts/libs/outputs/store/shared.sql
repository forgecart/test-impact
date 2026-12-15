-- name: GetShared :one
SELECT id FROM shared WHERE id = $1;
