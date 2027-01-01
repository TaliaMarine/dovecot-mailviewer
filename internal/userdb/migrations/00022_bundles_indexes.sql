-- +goose Up
-- Finding what the bundle jobs still have to do must not read every message: the header read looks for messages whose signals are
-- NULL, and the scorer for messages in state 'text' whose signals are known.
create index contents_hdr_unread_idx on contents (id) where hdr_signals is null and state <> 'removed';
create index contents_sender_lower_idx on contents (lower(from_addr));

-- +goose Down
drop index contents_sender_lower_idx;
drop index contents_hdr_unread_idx;
