-- name: GetOwner :one
select user_id from owner;

-- name: SetOwner :exec
insert into owner (user_id) values ($1) on conflict do nothing;
