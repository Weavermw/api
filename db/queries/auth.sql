-- Authentication: users, sessions, opaque tokens, permission lookups.
-- Users are a global identity; every row is addressed by public_id (BINARY(16))
-- at the API edge and by the BIGINT id only inside these joins.

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = ? AND deleted_at IS NULL;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByPublicID :one
SELECT * FROM users WHERE public_id = ? AND deleted_at IS NULL;

-- name: CreateUser :execresult
INSERT INTO users (public_id, email, phone, password_hash, first_name, last_name, status)
VALUES (?, ?, ?, ?, ?, ?, 'active');

-- An invited person has no password yet, so the account stays disabled until
-- the invitation is accepted. Login already refuses status = 'disabled'.
-- name: CreateInvitedUser :execresult
INSERT INTO users (public_id, email, phone, password_hash, first_name, last_name, status)
VALUES (?, ?, NULL, ?, ?, ?, 'disabled');

-- name: UpdateUser :exec
UPDATE users SET email = ?, phone = ?, first_name = ?, last_name = ?, avatar_url = ?, updated_at = NOW(6)
WHERE id = ?;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = ?, failed_login_count = 0, locked_until = NULL, updated_at = NOW(6)
WHERE id = ?;

-- name: UpdateUserLastLogin :exec
UPDATE users SET last_login_at = NOW(6), failed_login_count = 0, locked_until = NULL WHERE id = ?;

-- name: IncrementFailedLogin :exec
UPDATE users SET failed_login_count = failed_login_count + 1 WHERE id = ?;

-- name: LockUserUntil :exec
UPDATE users SET failed_login_count = failed_login_count + 1, locked_until = ? WHERE id = ?;

-- name: MarkEmailVerified :exec
UPDATE users SET email_verified_at = NOW(6), updated_at = NOW(6) WHERE id = ?;

-- name: DeactivateUser :exec
UPDATE users SET status = 'disabled', updated_at = NOW(6) WHERE id = ?;

-- name: ActivateUser :exec
UPDATE users SET status = 'active', updated_at = NOW(6) WHERE id = ?;

-- name: DeleteUser :exec
UPDATE users SET deleted_at = NOW(6), updated_at = NOW(6) WHERE id = ?;

-- Sessions -------------------------------------------------------------------

-- name: CreateSession :execresult
INSERT INTO sessions (public_id, user_id, company_id, family_id, refresh_token_hash, user_agent, ip_address, device_name, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSessionByPublicID :one
SELECT * FROM sessions WHERE public_id = ? AND revoked_at IS NULL;

-- name: GetSessionByRefreshTokenHash :one
SELECT * FROM sessions
WHERE refresh_token_hash = ? AND revoked_at IS NULL AND expires_at > NOW(6);

-- Reuse detection: a revoked token that is presented again means the family
-- was stolen, so every session in it is revoked. This query must see revoked
-- rows too, which is why it is separate from the one above.
-- name: GetAnySessionByRefreshTokenHash :one
SELECT * FROM sessions WHERE refresh_token_hash = ?;

-- name: GetActiveSessionByUserAndCompany :one
SELECT * FROM sessions
WHERE user_id = ? AND company_id = ? AND revoked_at IS NULL AND expires_at > NOW(6)
ORDER BY last_used_at DESC
LIMIT 1;

-- name: RotateSessionRefreshToken :exec
UPDATE sessions
SET refresh_token_hash = ?, last_used_at = NOW(6)
WHERE public_id = ?;

-- name: UpdateSessionLastUsed :exec
UPDATE sessions SET last_used_at = NOW(6) WHERE public_id = ?;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = NOW(6) WHERE public_id = ?;

-- name: RevokeSessionFamily :exec
UPDATE sessions SET revoked_at = NOW(6) WHERE family_id = ? AND revoked_at IS NULL;

-- name: RevokeAllUserSessions :exec
UPDATE sessions SET revoked_at = NOW(6) WHERE user_id = ? AND revoked_at IS NULL;

-- name: ListUserSessions :many
SELECT s.public_id, s.company_id, c.public_id AS company_public_id, c.name AS company_name,
       s.device_name, s.user_agent, s.ip_address, s.last_used_at, s.expires_at, s.created_at,
       (s.public_id = sqlc.arg('current_session') ) AS is_current
FROM sessions s
JOIN companies c ON c.id = s.company_id
WHERE s.user_id = sqlc.arg('user_id')
  AND s.revoked_at IS NULL
  AND s.expires_at > NOW(6)
ORDER BY s.last_used_at DESC
LIMIT ? OFFSET ?;

-- name: CountUserSessions :one
SELECT COUNT(*) AS total
FROM sessions s
WHERE s.user_id = ?
  AND s.revoked_at IS NULL
  AND s.expires_at > NOW(6);

-- Email verification / password reset tokens ---------------------------------

-- name: CreateAuthToken :exec
INSERT INTO auth_tokens (user_id, purpose, token_hash, expires_at)
VALUES (?, ?, ?, ?);

-- name: GetAuthTokenByHash :one
SELECT * FROM auth_tokens
WHERE token_hash = ? AND purpose = ? AND used_at IS NULL AND expires_at > NOW(6);

-- name: MarkAuthTokenUsed :exec
UPDATE auth_tokens SET used_at = NOW(6) WHERE id = ?;

-- name: ExpireAuthTokensForUser :exec
UPDATE auth_tokens
SET used_at = NOW(6)
WHERE user_id = ? AND purpose = ? AND used_at IS NULL;

-- Permission lookups ---------------------------------------------------------

-- name: ListMemberPermissionCodes :many
SELECT p.code
FROM company_members cm
JOIN role_permissions rp ON rp.role_id = cm.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE cm.user_id = ?
  AND cm.company_id = ?
  AND cm.status = 'active';

-- Used by the RBAC middleware, which only ever sees the public IDs carried in
-- the JWT. Never accept a numeric company id from the request.
-- name: ListPermissionCodesByPublicID :many
SELECT p.code
FROM company_members cm
JOIN users u ON u.id = cm.user_id AND u.public_id = sqlc.arg('user_public_id')
JOIN companies c ON c.id = cm.company_id AND c.public_id = sqlc.arg('company_public_id')
JOIN role_permissions rp ON rp.role_id = cm.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE cm.status = 'active';
