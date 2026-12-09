-- name: UpsertAdmin :one
INSERT INTO users (username, password_hash, role, is_active)
VALUES ($1, $2, 'admin', TRUE)
ON CONFLICT (username) DO UPDATE
SET password_hash = EXCLUDED.password_hash, role = 'admin', is_active = TRUE, updated_at = NOW()
RETURNING id;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: GetLoginUser :one
SELECT id, username, password_hash, role, is_active FROM users WHERE username = $1;

-- name: LockLoginUser :one
SELECT id, username, password_hash, role, is_active FROM users WHERE id = $1 FOR UPDATE;

-- name: DeleteExpiredUserSessions :exec
DELETE FROM sessions WHERE user_id = $1 AND expires_at <= NOW();

-- name: CreateSession :one
INSERT INTO sessions (user_id, token_hash, expires_at)
VALUES ($1, $2, NOW() + INTERVAL '7 days')
RETURNING expires_at;

-- name: GetAuthenticatedUser :one
SELECT u.id, u.username, u.role, (s.last_seen_at <= NOW() - INTERVAL '1 minute') AS needs_touch
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > NOW() AND u.is_active = TRUE;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = NOW()
WHERE token_hash = $1 AND last_seen_at <= NOW() - INTERVAL '1 minute' AND expires_at > NOW();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;
