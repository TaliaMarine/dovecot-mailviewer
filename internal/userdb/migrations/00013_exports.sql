-- +goose Up
-- Exports (docs/spec/09): a selection written to a file by a job, kept for a while, and downloaded through the app.
create table exports (
  id          bigint generated always as identity primary key,
  format      text not null check (format in ('eml-zip', 'mbox', 'csv', 'json')),
  selection   jsonb not null,
  state       text not null default 'queued' check (state in ('queued', 'running', 'done', 'failed')),
  total       integer not null default 0,      -- messages in the selection when the job started
  done        integer not null default 0,      -- messages written so far
  missing     integer not null default 0,      -- messages that could not be fetched (gone from the server)
  filename    text,                            -- the name the person downloads it as
  stored_name text,                            -- the name in the export directory
  size_bytes  bigint,
  error       text,
  created_at  timestamptz not null default now(),
  finished_at timestamptz,
  expires_at  timestamptz not null
);
create index exports_recent_idx on exports (created_at desc);

-- +goose Down
drop table exports;
