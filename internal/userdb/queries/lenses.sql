-- name: ListLenses :many
select id, name, query_text, created_at, last_viewed_at, last_count from lenses order by created_at, id;

-- name: GetLens :one
select id, name, query_text, created_at, last_viewed_at, last_count from lenses where id = $1;

-- name: InsertLens :one
-- A new lens counts as looked at: its first "new" count starts from now.
insert into lenses (name, query_text, last_viewed_at) values ($1, $2, now())
returning id, name, query_text, created_at, last_viewed_at, last_count;

-- name: UpdateLens :one
update lenses set name = $2, query_text = $3 where id = $1
returning id, name, query_text, created_at, last_viewed_at, last_count;

-- name: DeleteLens :execrows
delete from lenses where id = $1;

-- name: MarkLensViewed :exec
update lenses set last_viewed_at = now(), last_count = $2 where id = $1;
