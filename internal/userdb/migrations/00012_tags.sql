-- +goose Up
-- Tags and bulk batches (docs/spec/06 §1, 12 §7, 13). Tags are the person's own and never written to IMAP (G-03). A batch is a
-- selection and an action that is staged, applied and, for 24 hours, undone; the rows it changed are kept so that undo restores
-- exactly what was there.

create table tags (
  id         bigint generated always as identity primary key,
  name       text not null,
  color      text,
  created_at timestamptz not null default now()
);
create unique index tags_name_key on tags (lower(name));

create table content_tags (
  content_id bigint not null references contents on delete cascade,
  tag_id     bigint not null references tags on delete cascade,
  stable_key text not null,                       -- so the tag can be linked again after the cache is rebuilt
  source     text not null default 'user' check (source in ('user', 'rule', 'ai', 'mcp', 'imap')),
  created_at timestamptz not null default now(),
  primary key (content_id, tag_id)
);
create index content_tags_tag_idx on content_tags (tag_id, content_id);

create table bulk_batches (
  id          bigint generated always as identity primary key,
  kind        text not null check (kind in ('tag.add', 'tag.remove')),
  tag_id      bigint not null references tags on delete cascade,
  selection   jsonb not null,                     -- {"query": "...", "ids": [...], "exclude_ids": [...]}
  state       text not null default 'staged' check (state in ('staged', 'applied', 'undone')),
  matched     integer not null default 0,         -- messages the selection matched when last counted
  would_change integer not null default 0,        -- of those, the ones the action would change, when staged
  changed     integer not null default 0,         -- messages the action changed when applied
  created_at  timestamptz not null default now(),
  applied_at  timestamptz,
  undone_at   timestamptz,
  expires_at  timestamptz not null default now() + interval '24 hours'  -- until when it can be applied (staged) or undone (applied)
);
create index bulk_batches_recent_idx on bulk_batches (created_at desc);

-- The messages an applied batch changed, with what a removal took away, so that undo is exact.
create table bulk_changes (
  batch_id        bigint not null references bulk_batches on delete cascade,
  content_id      bigint not null,
  prev_source     text,
  prev_created_at timestamptz,
  primary key (batch_id, content_id)
);

-- +goose Down
drop table bulk_changes;
drop table bulk_batches;
drop table content_tags;
drop table tags;
