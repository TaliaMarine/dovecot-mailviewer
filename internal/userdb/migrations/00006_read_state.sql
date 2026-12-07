-- +goose Up
-- App-only read state (docs/spec/03 §3, G-03a): a message is read when it has a row here. The server's \Seen flag is
-- kept as the server has it and is never used for unread, and nothing in this table is ever written back to the server.
create table read_state (
  content_id bigint primary key references contents,
  read_at    timestamptz not null default now()
);

-- +goose Down
drop table read_state;
