-- +goose Up
-- Rules (docs/spec/06 §3): when a message matches a query, do these things to it. The actions are the app's own (a tag, a case);
-- there are no mailbox actions (G-03). A rule is applied to mail that arrives after it was made; what it would do to mail that is
-- already here is staged as a bulk batch first, with a preview, and can be undone.
create table rules (
  id              bigint generated always as identity primary key,
  name            text not null check (length(btrim(name)) between 1 and 80),
  query           text not null check (length(btrim(query)) > 0),
  enabled         boolean not null default true,
  -- Every message with an id up to this one has been looked at by this rule. New rules start at the newest message, so that they
  -- apply to new mail only; the worker moves it forward once the text of the messages has been read.
  applied_through bigint not null default 0,
  matched_total   bigint not null default 0,      -- messages the worker has acted on
  last_run_at     timestamptz,
  created_at      timestamptz not null default now(),
  updated_at      timestamptz not null default now()
);
create unique index rules_name_key on rules (lower(name));

-- A rule's actions. Deleting a tag or a case takes it out of the rules that used it.
create table rule_actions (
  id      bigint generated always as identity primary key,
  rule_id bigint not null references rules on delete cascade,
  tag_id  bigint references tags on delete cascade,
  case_id bigint references cases on delete cascade,
  check ((tag_id is not null) <> (case_id is not null))
);
create index rule_actions_rule_idx on rule_actions (rule_id);

-- +goose Down
drop table rule_actions;
drop table rules;
