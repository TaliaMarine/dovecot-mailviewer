-- name: ListIgnoreRules :many
select id, name, query_text, active, created_at from ignore_rules order by created_at, id;

-- name: InsertIgnoreRule :one
insert into ignore_rules (name, query_text) values ($1, $2) returning id, name, query_text, active, created_at;

-- name: DeleteIgnoreRule :execrows
delete from ignore_rules where id = $1;

-- name: UpsertSuppression :exec
insert into suppressions (content_id, kind) values ($1, $2) on conflict do nothing;

-- name: DeleteSuppression :exec
delete from suppressions where content_id = $1 and kind = $2;

-- name: InsertActivity :exec
insert into activity (kind, detail) values ($1, $2);

-- name: ContentOfMessage :one
-- The message a copy of a folder is: the content of that UID, in that UIDVALIDITY of that folder.
select l.content_id from message_locations l join mailboxes m on m.id = l.mailbox_id
where m.name = $1 and l.uidvalidity = $2 and l.uid = $3 and l.expunged_at is null
order by l.internal_date desc limit 1;
