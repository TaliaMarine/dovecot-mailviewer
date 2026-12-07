-- +goose Up
-- The mirror of the user's Dovecot mailbox (03 §3-4): what the server has, as far as the index has caught up.
-- It can always be thrown away and rebuilt from IMAP. Nothing the user owns is stored in these tables: what they own
-- refers to a message by its stable key, never by an id from here.

create table mailboxes (
  id             bigint generated always as identity primary key,
  name           text not null unique,
  delimiter      text,
  special_use    text,
  -- The mailbox as it was when the index last looked.
  uidvalidity    bigint,
  uidnext        bigint,
  highest_modseq bigint,
  messages       int not null default 0,        -- what the server said it holds
  unseen         int not null default 0,        -- the server's \Seen flag, not the app's read state (G-03a)
  -- The state of the sync of this mailbox, and how far the first pass is.
  sync_state     text not null default 'new' check (sync_state in ('new', 'syncing', 'ready', 'error')),
  pending        int not null default 0,        -- messages still to fetch in the running pass
  excluded       boolean not null default false, -- the user left it out of the index; still browsable live
  last_synced_at timestamptz,
  last_error     text,
  gone_at        timestamptz                    -- the folder no longer exists on the server
);

-- One row per distinct message of the user, however many folders hold a copy. The key is the Message-ID when there
-- is one, so a message that is moved or copied is the same message and keeps what the user attached to it.
create table contents (
  id             bigint generated always as identity primary key,
  stable_key     text not null unique,
  sha256         bytea,                           -- of the raw message, once its text has been read
  message_id     text,
  in_reply_to    text[] not null default '{}',
  references_ids text[] not null default '{}',
  sent_at        timestamptz,                     -- the Date header
  received_at    timestamptz not null,            -- INTERNALDATE of the earliest copy
  subject        text not null default '',
  subject_norm   text not null default '',        -- without Re:, Fwd: and [list] tags, for threading
  from_addr      text,
  from_name      text,
  from_domain    text,
  to_addrs       jsonb not null default '[]',
  cc_addrs       jsonb not null default '[]',
  reply_to       jsonb not null default '[]',
  list_id        text,
  size_bytes     bigint not null default 0,
  has_attachments boolean not null default false,
  -- metadata: the envelope is known. text: the body has been read too. removed: no copy is left on the server
  -- (a tombstone, G-17): what remains is the metadata, so that notes and cases can still say what they referred to.
  state          text not null default 'metadata' check (state in ('metadata', 'text', 'removed')),
  removed_at     timestamptz
);
create index contents_received_idx on contents (received_at desc, id desc);
create index contents_from_idx on contents (from_addr);
create index contents_message_id_idx on contents (message_id);

-- Where a message is: one row per copy per folder.
create table message_locations (
  mailbox_id   bigint not null references mailboxes on delete cascade,
  uidvalidity  bigint not null,
  uid          bigint not null,
  content_id   bigint not null references contents,
  flags        text[] not null default '{}',     -- \Seen, \Flagged, ...
  keywords     text[] not null default '{}',     -- other clients' keywords, imported read-only (G-03)
  modseq       bigint,
  internal_date timestamptz not null,
  expunged_at  timestamptz,
  primary key (mailbox_id, uidvalidity, uid)
);
create index message_locations_content_idx on message_locations (content_id);
create index message_locations_live_idx on message_locations (mailbox_id, internal_date desc) where expunged_at is null;

-- +goose Down
drop table message_locations;
drop table contents;
drop table mailboxes;
