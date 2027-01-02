-- +goose Up
-- The file browser and the attachment shelf read, for every message that has attachments, only its id, its arrival, its conversation and
-- its sender (docs/spec/15 §9.4). This index holds exactly those, so that the scan is an index-only scan that does not touch the wide
-- rows of contents (about 100 ms of 450 at 100,000 messages).
create index contents_files_idx on contents (id) include (received_at, thread_id, from_addr, from_domain) where has_attachments;

-- +goose Down
drop index contents_files_idx;
