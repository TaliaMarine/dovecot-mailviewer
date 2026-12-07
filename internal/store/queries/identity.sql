-- name: UpsertUser :one
-- Called at every sign-in. The role always follows the IdP's groups, so it is rewritten here.
insert into users (oidc_issuer, oidc_sub, email, display_name, role, last_login_at)
values ($1, $2, $3, $4, $5, now())
on conflict (oidc_issuer, oidc_sub) do update
  set email = excluded.email, display_name = excluded.display_name, role = excluded.role, last_login_at = now()
returning *;

-- name: GetUser :one
select * from users where id = $1;

-- name: SetUserRole :exec
update users set role = $2 where id = $1;

-- name: SetUserStatus :exec
update users set status = $2 where id = $1;

-- name: CreateUserSecret :exec
-- The first sign-in creates the data key. A second concurrent first sign-in keeps the winner's key.
insert into user_secrets (user_id, wrapped_dek) values ($1, $2) on conflict (user_id) do nothing;

-- name: GetUserSecret :one
select * from user_secrets where user_id = $1;

-- name: CreateSession :exec
-- All three timestamps come from the application's clock, the same one that later compares them.
insert into sessions (id_hash, user_id, oidc_sid, csrf_secret, id_token_enc, refresh_token_enc, created_at, last_seen_at, groups_checked_at, expires_at, ip, user_agent)
values ($1, $2, $3, $4, $5, $6, sqlc.arg('now'), sqlc.arg('now'), sqlc.arg('now'), $7, $8, $9);

-- name: GetSession :one
select sqlc.embed(sessions), sqlc.embed(users)
from sessions join users on users.id = sessions.user_id
where sessions.id_hash = $1;

-- name: TouchSession :exec
update sessions set last_seen_at = $2 where id_hash = $1;

-- name: LockSession :one
-- Taken inside a transaction before refreshing tokens, so two requests (or two replicas) never spend the same
-- rotating refresh token at once.
select groups_checked_at, id_token_enc, refresh_token_enc from sessions where id_hash = $1 for update;

-- name: SetSessionTokens :exec
-- After a refresh: the IdP may rotate the refresh token (keep the old one when it does not), and groups were just re-checked.
update sessions
set id_token_enc = coalesce(sqlc.narg('id_token_enc'), id_token_enc),
    refresh_token_enc = coalesce(sqlc.narg('refresh_token_enc'), refresh_token_enc),
    groups_checked_at = sqlc.arg('now')
where id_hash = sqlc.arg('id_hash');

-- name: DeleteSession :exec
delete from sessions where id_hash = $1;

-- name: DeleteSessionsByOIDCSid :execrows
delete from sessions where oidc_sid = $1;

-- name: DeleteSessionsByUser :execrows
delete from sessions where user_id = $1;

-- name: DeleteSessionsBySubject :execrows
delete from sessions where user_id in (select id from users where oidc_issuer = $1 and oidc_sub = $2);

-- name: DeleteExpiredSessions :execrows
delete from sessions where expires_at < now() - make_interval(days => $1::int);

-- name: InsertAudit :exec
insert into audit_log (actor_user_id, actor_kind, target_user_id, action, object, result, details, ip, request_id)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: SetImapLogin :exec
-- Fails with a unique violation when another account already uses this Dovecot login.
update users set imap_login = $2 where id = $1;

-- name: ClearImapLogin :exec
update users set imap_login = null where id = $1;

-- name: StoreImapPassword :exec
-- A successful connect: the password is stored sealed, and any earlier failure is forgotten.
update user_secrets
set imap_password_enc = $2, password_verified_at = sqlc.arg('now'), password_failing_since = null, rotated_at = sqlc.arg('now')
where user_id = $1;

-- name: ClearImapPassword :exec
update user_secrets
set imap_password_enc = null, password_verified_at = null, password_failing_since = null
where user_id = $1;

-- name: MarkImapPasswordFailing :exec
-- The server refused a password that used to work. Keep the first time, so "failing since" means since.
update user_secrets set password_failing_since = coalesce(password_failing_since, sqlc.arg('now')::timestamptz) where user_id = $1;

-- name: ListSyncableUsers :many
-- Users whose mailbox can be read: connected, active, and the stored password not known to be wrong.
select u.id from users u
join user_secrets s on s.user_id = u.id
where u.imap_login is not null and s.imap_password_enc is not null and s.password_failing_since is null and u.status = 'active'
order by u.id;
