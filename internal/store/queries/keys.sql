-- name: ListSecretsForKeys :many
-- One page of the wrapped data keys, for key rotation and verification. Keyset paging by user id.
select user_id, wrapped_dek, imap_password_enc from user_secrets where user_id > $1 order by user_id limit $2;

-- name: RewrapDEK :execrows
-- Compare and swap: only when the stored value is still the one that was read, so a concurrent change is never
-- overwritten.
update user_secrets set wrapped_dek = $3 where user_id = $1 and wrapped_dek = $2;
