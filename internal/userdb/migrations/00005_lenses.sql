-- +goose Up
-- Lenses (docs/spec/05 §6): saved queries that show up in the sidebar with a live count. A lens is only its query and
-- the moment it was last looked at; what it matches is worked out when it is asked for, so it is always current and
-- never hides or shows anything the planner would not.
create table lenses (
  id             bigint generated always as identity primary key,
  name           text not null check (length(name) between 1 and 100),
  query_text     text not null check (length(query_text) between 1 and 500),
  created_at     timestamptz not null default now(),
  last_viewed_at timestamptz,          -- "new since last view" counts from here
  last_count     int                   -- what the count was then
);
-- Names are what other lenses refer to (lens:"VIPs"), so they are unique without regard to case.
create unique index lenses_name_idx on lenses (lower(name));

-- +goose Down
drop table lenses;
