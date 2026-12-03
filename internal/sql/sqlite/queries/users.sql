-- name: CreateUser :one
INSERT INTO users (id, username, password_hash, is_admin)
VALUES (?, ?, ?, ?)
RETURNING id, username, password_hash, is_admin, created_at;
