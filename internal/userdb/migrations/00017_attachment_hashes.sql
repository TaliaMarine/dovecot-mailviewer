-- +goose Up
-- The attachment shelf (docs/spec/06 §7): each attachment gets the SHA-256 of its bytes, so that the same file sent many times is one
-- item with a count. The hash is computed by the text pass while it has the bytes in hand; the bytes are never stored.
alter table attachments add column sha256 bytea;
create index attachments_sha256_idx on attachments (sha256) where sha256 is not null;

-- Messages indexed before now have attachments without a hash: the text pass reads each of them once more, as it did in 00011,
-- and records it. (Attachments of a message are replaced as a whole when it is read again.)
update contents set attachments_read = false where state = 'text' and has_attachments;

-- +goose Down
drop index attachments_sha256_idx;
alter table attachments drop column sha256;
