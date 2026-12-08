-- +goose Up
-- Threads (docs/spec/04 §3, 03 §3): messages that belong to one conversation, across every folder. A thread's id is the
-- lowest content id among its members, so it stays the same as messages arrive. Computed by the app, not by the server
-- (Dovecot's THREAD is per folder).
create table threads (
  id            bigint primary key,
  subject_norm  text not null default '',   -- of the earliest message
  first_at      timestamptz not null,
  last_at       timestamptz not null,
  message_count int not null default 0
);
alter table contents add column thread_id bigint;
create index contents_thread_idx on contents (thread_id);
-- Messages that have no thread yet: a pass rebuilds the threads when there are any, so indexes made before threads
-- existed get them without a special step.
create index contents_unthreaded_idx on contents (id) where thread_id is null;

-- +goose Down
drop index contents_unthreaded_idx;
drop index contents_thread_idx;
alter table contents drop column thread_id;
drop table threads;
