-- name: ListSecretsForKeys :many
-- One page of the wrapped data keys, for key rotation and verification, with what is sealed under each. Keyset
-- paging by user id.
select s.user_id, s.wrapped_dek, s.imap_password_enc, d.password_enc as userdb_password_enc
from user_secrets s left join user_databases d on d.user_id = s.user_id
where s.user_id > $1 order by s.user_id limit $2;

-- name: RewrapDEK :execrows
-- Compare and swap: only when the stored value is still the one that was read, so a concurrent change is never
-- overwritten.
update user_secrets set wrapped_dek = $3 where user_id = $1 and wrapped_dek = $2;
