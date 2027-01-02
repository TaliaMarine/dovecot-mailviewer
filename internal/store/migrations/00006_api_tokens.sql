-- +goose Up
-- Personal access tokens for the MCP endpoint (docs/spec/10 §2-3, 02 §5). Only a hash of the secret is kept. What a token may do is
-- its scopes and restrictions; what it did is its activity, the last 500 calls, and the audit log (actor_kind = token).
create table api_tokens (
  id            bigint generated always as identity primary key,
  user_id       bigint not null references users on delete cascade,
  name          text not null check (length(btrim(name)) between 1 and 80),
  prefix        text not null,                   -- the first characters of the secret, to recognise it in a list: frk_pat_ab12
  secret_hash   bytea not null unique,           -- SHA-256 of the whole secret
  scopes        text[] not null,
  restrictions  jsonb not null default '{}',     -- lenses, mailboxes, cases, excluded bundles, a date floor (10 §3)
  created_at    timestamptz not null default now(),
  rotated_at    timestamptz,
  expires_at    timestamptz,
  revoked_at    timestamptz,
  last_used_at  timestamptz,
  last_used_ip  inet,
  last_client   text                             -- the client name and version the client said it was
);
create index api_tokens_user_idx on api_tokens (user_id, created_at desc);

create table api_token_activity (
  id          bigint generated always as identity primary key,
  token_id    bigint not null references api_tokens on delete cascade,
  at          timestamptz not null default now(),
  tool        text not null,
  summary     text not null default '',          -- the arguments, shortened; never a message's content
  results     integer,
  latency_ms  integer not null default 0,
  ok          boolean not null default true,
  error       text
);
create index api_token_activity_token_idx on api_token_activity (token_id, id desc);

-- +goose Down
drop table api_token_activity;
drop table api_tokens;
