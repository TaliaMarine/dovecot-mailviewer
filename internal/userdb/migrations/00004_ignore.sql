-- +goose Up
-- Ignore (docs/spec/06 §8): hiding mail everywhere, reversibly. Rules are queries in the search language, evaluated
-- when a query runs (so a rule applies to history and to new mail alike, and deleting it un-hides exactly what it hid).
-- Manual ignores and exceptions are rows here. A message is hidden when it has a manual ignore, or matches an active
-- rule, unless it has an exception (a 'rehabilitated' row).

create table ignore_rules (
  id         bigint generated always as identity primary key,
  name       text not null check (length(name) between 1 and 200),
  query_text text not null check (length(query_text) between 1 and 500),
  active     boolean not null default true,
  created_at timestamptz not null default now()
);

create table suppressions (
  content_id bigint not null references contents,
  kind       text not null check (kind in ('ignored', 'rehabilitated')),
  created_at timestamptz not null default now(),
  primary key (content_id, kind)
);

-- Every change made by the person, for their own record (06 §8 Audit). Kept in their own database.
create table activity (
  id     bigint generated always as identity primary key,
  at     timestamptz not null default now(),
  kind   text not null check (kind in ('ignore', 'restore', 'rule_create', 'rule_delete')),
  detail jsonb not null default '{}'
);

-- +goose Down
drop table activity;
drop table suppressions;
drop table ignore_rules;
