-- name: MarkRead :exec
insert into read_state (content_id) values ($1) on conflict do nothing;

-- name: MarkUnread :exec
delete from read_state where content_id = $1;
