-- name: AllowImageSender :exec
insert into image_senders (user_id, address) values ($1, $2) on conflict do nothing;

-- name: ForgetImageSender :exec
delete from image_senders where user_id = $1 and address = $2;

-- name: ImageSenderAllowed :one
select exists (select 1 from image_senders where user_id = $1 and address = $2);

-- name: CountImageSenders :one
select count(*) from image_senders where user_id = $1;

-- name: ListImageSenders :many
select address from image_senders where user_id = $1 order by address;
