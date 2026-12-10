-- +goose Up
-- Notes (docs/spec/06 §1): a private note on a message, kept in the app and never written to IMAP. It is linked to the message by its
-- id in the index and by its stable key, so that it can be linked again after the index is rebuilt.
create table notes (
  content_id bigint primary key references contents on delete cascade,
  stable_key text not null,
  body       text not null check (length(btrim(body)) > 0 and length(body) <= 20000),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

-- +goose Down
drop table notes;
