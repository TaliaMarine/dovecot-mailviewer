-- +goose Up
-- Bundles (docs/spec/06 §2): every message is sorted by intent (Human, Newsletters, Receipts and invoices, ...) by a scorer that
-- uses rule features only. What the scorer learns from the mail server's headers is kept on the message as a compact set of
-- signals; the result is kept beside it. Both are derived and can be rebuilt; only the overrides are the person's own.

-- The facts the scorer needs from the headers (List-Unsubscribe, Auto-Submitted, Precedence, the sending service ...), as words
-- such as 'unsub', 'bulk', 'auto', 'esp:mailchimp', 'calendar'. NULL means the headers have not been read yet (mail indexed
-- before this column existed: a job reads just their headers); {} means they were read and said nothing; {unknown} means the
-- server no longer had the message to ask.
alter table contents add column hdr_signals text[];

-- The bundle of a message, when it was scored. A message with no row here has not been scored yet. The row says which bundle,
-- how sure, why (the features that drove it, in words), who decided ('rules': the scorer, 'override': a correction of the
-- person's for the sender), with which version of the scorer, and how many times the person had written to the sender then
-- (so that a message scored before that first reply can be scored again after it).
create table content_bundles (
  content_id     bigint primary key references contents,
  bundle         text not null,
  confidence     real not null check (confidence >= 0 and confidence <= 1),
  why            text[] not null default '{}',
  source         text not null check (source in ('rules', 'override')),
  scorer_version smallint not null,
  replies        integer not null default 0,
  scored_at      timestamptz not null default now()
);
create index content_bundles_bundle_idx on content_bundles (bundle, content_id);

-- "This is Human": a correction for a sender. It wins over the scorer for every message from that address, the ones that are here
-- and the ones that come. It is the person's own data and is never written to the mail server.
create table bundle_overrides (
  sender_address text primary key check (sender_address = lower(sender_address) and length(sender_address) between 3 and 254),
  bundle         text not null,
  created_at     timestamptz not null default now()
);

-- +goose Down
drop table bundle_overrides;
drop table content_bundles;
alter table contents drop column hdr_signals;
