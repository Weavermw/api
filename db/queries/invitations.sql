-- Invitations: an email + role offered to a company, accepted with an opaque
-- token whose SHA-256 hash is the only thing stored.

-- name: CreateInvitation :execresult
INSERT INTO invitations (public_id, company_id, email, role_id, token_hash, invited_by_user_id, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetInvitationByPublicID :one
SELECT i.*, r.code AS role_code, r.name AS role_name, r.public_id AS role_public_id
FROM invitations i
JOIN roles r ON r.id = i.role_id
WHERE i.company_id = sqlc.arg('company_id') AND i.public_id = sqlc.arg('public_id');

-- name: GetInvitationByTokenHash :one
SELECT i.*, r.code AS role_code, r.name AS role_name, r.public_id AS role_public_id,
       c.name AS company_name, c.slug AS company_slug, c.public_id AS company_public_id
FROM invitations i
JOIN roles r ON r.id = i.role_id
JOIN companies c ON c.id = i.company_id
WHERE i.token_hash = ?;

-- name: GetPendingInvitationByEmail :one
SELECT * FROM invitations
WHERE company_id = ? AND email = ? AND accepted_at IS NULL AND revoked_at IS NULL
LIMIT 1;

-- name: ListCompanyInvitations :many
SELECT i.public_id, i.email, i.expires_at, i.accepted_at, i.revoked_at, i.created_at,
       r.code AS role_code, r.name AS role_name, r.public_id AS role_public_id,
       u.public_id AS invited_by_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS invited_by_name
FROM invitations i
JOIN roles r ON r.id = i.role_id
JOIN users u ON u.id = i.invited_by_user_id
WHERE i.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'pending' AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > NOW(6))
       OR (sqlc.narg('status') = 'accepted' AND i.accepted_at IS NOT NULL)
       OR (sqlc.narg('status') = 'revoked' AND i.revoked_at IS NOT NULL)
       OR (sqlc.narg('status') = 'expired' AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at <= NOW(6)))
ORDER BY i.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountCompanyInvitations :one
SELECT COUNT(*) AS total
FROM invitations i
WHERE i.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'pending' AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > NOW(6))
       OR (sqlc.narg('status') = 'accepted' AND i.accepted_at IS NOT NULL)
       OR (sqlc.narg('status') = 'revoked' AND i.revoked_at IS NOT NULL)
       OR (sqlc.narg('status') = 'expired' AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at <= NOW(6)));

-- name: AcceptInvitation :exec
UPDATE invitations SET accepted_at = NOW(6) WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: RevokeInvitation :exec
UPDATE invitations SET revoked_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id') AND accepted_at IS NULL;
