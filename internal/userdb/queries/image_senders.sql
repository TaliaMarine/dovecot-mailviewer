-- name: AllowImageSender :exec
insert into image_senders (address) values ($1) on conflict do nothing;

-- name: ForgetImageSender :exec
delete from image_senders where address = $1;

-- name: ImageSenderAllowed :one
select exists (select 1 from image_senders where address = $1);

-- name: CountImageSenders :one
select count(*) from image_senders;

-- name: ListImageSenders :many
select address from image_senders order by address;
