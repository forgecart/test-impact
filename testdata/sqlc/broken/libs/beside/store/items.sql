-- name: GetItem :one
SELECT id, name FROM items WHERE id = $1;

-- name: CountItems :one
SELECT count(*) FROM items;

-- name: InsertItems :batchexec
INSERT INTO items (name) VALUES ($1);
