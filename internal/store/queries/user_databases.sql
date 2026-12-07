-- name: GetUserDatabase :one
select * from user_databases where user_id = $1;

-- name: InsertUserDatabase :one
-- Provisioning starts here. A second concurrent start keeps the first one's row (and so its password).
insert into user_databases (user_id, db_name, role_name, password_enc) values ($1, $2, $3, $4)
on conflict (user_id) do update set user_id = excluded.user_id
returning *;

-- name: MarkUserDatabaseReady :exec
update user_databases set state = 'ready', schema_version = $2, ready_at = coalesce(ready_at, now()) where user_id = $1;

-- name: DeleteUserDatabase :exec
delete from user_databases where user_id = $1;

-- name: ListUserDatabases :many
select * from user_databases order by user_id;
