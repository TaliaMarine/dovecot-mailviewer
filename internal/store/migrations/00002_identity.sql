-- +goose Up
-- Identity, sessions and audit (03 §4, 02). These live in the control database. Mail and everything derived
-- from it live in each user's own database (ISO-1).

create table users (
  id               bigint generated always as identity primary key,
  oidc_issuer      text not null,
  oidc_sub         text not null,
  email            text,
  display_name     text,
  -- Set when the user connects a Dovecot mailbox (02 §3). Null until then, because sign-in comes first.
  imap_login       text,
  role             text not null check (role in ('user', 'admin')),
  credential_mode  text not null default 'password' check (credential_mode = 'password'),
  status           text not null default 'active' check (status in ('active', 'disabled', 'pending_mapping')),
  locale           text,
  timezone         text,
  created_at       timestamptz not null default now(),
  last_login_at    timestamptz,
  unique (oidc_issuer, oidc_sub)
);
create unique index users_imap_login_key on users (imap_login) where imap_login is not null;

-- Per-user key material (02 §4). The data key is created at first sign-in; the IMAP password arrives later.
create table user_secrets (
  user_id                 bigint primary key references users on delete cascade,
  wrapped_dek             bytea not null,
  imap_password_enc       bytea,
  password_verified_at    timestamptz,
  password_failing_since  timestamptz,
  rotated_at              timestamptz
);

create table sessions (
  id_hash            bytea primary key,                 -- SHA-256 of the cookie value; the cookie itself is never stored
  user_id            bigint not null references users on delete cascade,
  oidc_sid           text,                              -- the IdP's session id, for back-channel logout
  csrf_secret        bytea not null,
  id_token_enc       bytea,                             -- sealed with the user's data key; the hint for RP-initiated logout
  refresh_token_enc  bytea,                             -- sealed with the user's data key
  groups_checked_at  timestamptz not null,              -- last time the IdP confirmed this person's groups
  created_at         timestamptz not null default now(),
  last_seen_at       timestamptz not null default now(),
  expires_at         timestamptz not null,
  ip                 inet,
  user_agent         text
);
create index sessions_user_idx on sessions (user_id);
create index sessions_oidc_sid_idx on sessions (oidc_sid) where oidc_sid is not null;
create index sessions_expires_idx on sessions (expires_at);

-- Audit (14). Partitioned by month so retention is a DROP. A default partition guarantees an insert never fails
-- for want of a partition. frk_ensure_audit_partitions() adds the coming months and runs at every start.
create table audit_log (
  id              bigint generated always as identity,
  at              timestamptz not null default now(),
  actor_user_id   bigint,
  actor_kind      text not null check (actor_kind in ('user', 'admin', 'token', 'system')),
  target_user_id  bigint,
  action          text not null,
  object          text,
  result          text not null default 'ok',
  details         jsonb,
  ip              inet,
  request_id      text,
  primary key (id, at)
) partition by range (at);
create table audit_log_default partition of audit_log default;
create index audit_log_actor_idx on audit_log (actor_user_id, at desc);
create index audit_log_action_idx on audit_log (action, at desc);

-- +goose StatementBegin
create function frk_ensure_audit_partitions(months_ahead int default 3) returns void
language plpgsql as $$
declare
  m date;
  i int;
begin
  for i in 0..months_ahead loop
    m := (date_trunc('month', now()) + make_interval(months => i))::date;
    begin
      execute format('create table if not exists %I partition of audit_log for values from (%L) to (%L)',
        'audit_log_' || to_char(m, 'YYYY_MM'), m, (m + interval '1 month')::date);
    exception when check_violation or invalid_object_definition then
      -- Rows for that month are already in the default partition: leave them there.
      raise notice 'audit partition for % not created', m;
    end;
  end loop;
end $$;
-- +goose StatementEnd

select frk_ensure_audit_partitions(3);

-- +goose Down
drop function frk_ensure_audit_partitions(int);
drop table audit_log;
drop table sessions;
drop table user_secrets;
drop table users;
