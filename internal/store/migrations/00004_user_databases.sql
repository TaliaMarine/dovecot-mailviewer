-- +goose Up
-- Each user's mail, and everything derived from it, lives in a database of their own with a role of their own
-- (ISO-1). This table is the control database's record of that: where it is and how to connect. The role's password
-- is sealed with the user's data key, like every other secret.
create table user_databases (
  user_id        bigint primary key references users on delete cascade,
  db_name        text not null unique,
  role_name      text not null unique,
  password_enc   bytea not null,              -- sealed with the user's data key, purpose "userdb-password"
  state          text not null default 'provisioning' check (state in ('provisioning', 'ready')),
  schema_version bigint,                      -- the newest migration applied to that database
  created_at     timestamptz not null default now(),
  ready_at       timestamptz
);

-- +goose Down
drop table user_databases;
