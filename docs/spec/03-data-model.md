# 03 — Data model (PostgreSQL)

Postgres holds three kinds of data:

| Kind | Rebuildable from IMAP? | Examples |
|---|---|---|
| **Mirror** | yes | mailboxes, message locations, flags, envelope, text, attachments index |
| **Derived** | yes (costs AI time) | embeddings, entities, briefings, AI classifications in `suggested` state |
| **User-owned** | **no**, must be backed up | tags, lenses, cases, notes, accepted/rejected classifications, taxonomies, reports, tokens, settings |

`frk cache drop --user X` deletes only mirror and derived data. User-owned rows survive. They re-attach to messages by **stable message key** (§3), not by internal IDs.

## 1. Extensions

`pgvector` (vectors, HNSW, `halfvec`), `ltree` (category paths), `pg_trgm` (fuzzy address/subject), `unaccent`, `btree_gin`, `pgcrypto`. Optional: `pg_search` (ParadeDB BM25), see 05-search §4.

## 2. Partitioning and scale

- **Partitioning by user is dropped.** With at most 5 users, `user_id` partitions would be 5 uneven pieces and do nothing for the real problem (one mailbox growing past 5M messages, G-05a).
- Large tables (`contents`, `message_locations`, `content_chunks`, `entity_mentions`, `classifications`, `attachments`, `raw_store`) are **range-partitioned by `year`**, where `year = extract(year from received_at)`. `year` is copied into each child table and is part of every primary key, because Postgres requires that. Queries for recent mail touch only recent partitions. Each partition has its own HNSW index, which keeps index builds and vacuum bounded.
- Sizing (estimate, to be measured in P2): 5 users × 5M messages ≈ 25M messages. At about 4 KB of extracted text per message that is roughly 100 GB of text before indexes. Embeddings at about 2 chunks per message, 768-dim `halfvec` (about 1.5 KB per chunk), come to roughly 75 GB before the HNSW index. These are planning numbers, not benchmarks.
- Embedding coverage is the whole archive (G-22). The backfill runs in a night window, and new mail is embedded first.
- **Per-user databases (ISO-1), as built:** the schema below is applied to each user's own database (`internal/userdb`, docs/ops/databases.md). Instead of a `user_id` column on every table, each database has a one-row `owner` table that is checked whenever it is opened (decision DB-2). Year partitioning is not applied yet and will be decided on measurements (decision DB-4).
- The DDL below is abridged. Authoritative DDL lives in `internal/store/migrations`.

## 3. Identity of a message

IMAP identity is `(mailbox, UIDVALIDITY, UID)`. That is unstable: UIDVALIDITY can reset, and moves change UIDs. So the app keeps three layers:

```
content (unique body per user, key = sha256 of normalized raw RFC822) ─┐
   ▲                                                                   │
location (mailbox_id, uidvalidity, uid, flags, modseq) ───────────────┘  many locations → one content
   ▲
stable message key = user_id + Message-ID header (+ content hash fallback when Message-ID is missing/duplicated)
```

User-owned annotations (tags, case membership, accepted classifications, notes) attach to **content_id**. Each also stores `stable_key` so it can re-link after a cache rebuild. Because the partitioned tables need `year` in their keys, user-owned tables reference content by `stable_key` with no foreign key, and the link is resolved in the application.

### Tombstones (G-17)

When a message is expunged on the server (no remaining location), the app does not delete the content row. It drops `body_text`, `body_text_clean`, `snippet`, `raw` and attachment text, sets `expunged_at` on its locations, and marks the content `removed_from_server`. The row keeps metadata, `sha256` and `stable_key`, so cases, notes and report snapshots still show what they referred to ("removed from server, 14 Mar 2026"). Restoring the body is impossible by design.

## 4. Core schema (abridged DDL, authoritative in `internal/store/migrations`)

```sql
-- identity: lives in the control database (users, user_secrets, sessions, audit_log, River). As built in
-- migration 00002. It differs from this sketch where sign-in comes before connecting a mailbox:
-- users.imap_login and user_secrets.imap_password_enc are nullable until the mailbox is connected, sessions
-- also store oidc_sid, id_token_enc, refresh_token_enc and groups_checked_at, and audit_log has a result column.
create table users (
  id bigint generated always as identity primary key,
  oidc_issuer text not null, oidc_sub text not null,
  email text, display_name text, imap_login text unique,
  role text not null check (role in ('user','admin')),
  credential_mode text not null default 'password',  -- only 'password' in v1 (G-07)
  status text not null default 'active',            -- active | disabled | pending_mapping
  locale text, timezone text, created_at timestamptz default now(), last_login_at timestamptz,
  unique (oidc_issuer, oidc_sub)
);
create table user_secrets (user_id bigint primary key references users on delete cascade,
  wrapped_dek bytea not null, imap_password_enc bytea,            -- AES-256-GCM, G-07; null until the mailbox is connected
  password_verified_at timestamptz, password_failing_since timestamptz, rotated_at timestamptz);
create table sessions (id_hash bytea primary key, user_id bigint references users on delete cascade,
  oidc_sid text, csrf_secret bytea, created_at timestamptz, last_seen_at timestamptz, expires_at timestamptz,
  ip inet, user_agent text);

-- mirror
create table mailboxes (
  id bigint generated always as identity primary key, user_id bigint not null,
  name text not null, delimiter text, special_use text,              -- \Archive \Sent \Trash \Junk \Drafts \All \Flagged
  uidvalidity bigint, uidnext bigint, highest_modseq bigint, messages int, unseen int,
  sync_state text, last_synced_at timestamptz, excluded boolean default false,   -- user can exclude e.g. Junk from indexing
  unique (user_id, name));

create table contents (
  id bigint generated always as identity, user_id bigint not null,
  sha256 bytea not null, message_id text, stable_key text not null,
  thread_id bigint, in_reply_to text, references_ids text[],
  sent_at timestamptz, received_at timestamptz,             -- Date header / INTERNALDATE (earliest)
  subject text, subject_norm text,                          -- RE:/FW:/[list] stripped, for threading
  from_addr text, from_name text, from_domain text,
  to_addrs jsonb, cc_addrs jsonb, reply_to jsonb, list_id text,
  size_bytes int, has_attachments boolean, attachment_count smallint,
  lang text,                                                -- detected (lingua-go / whatlanggo)
  snippet text,                                             -- 200 chars, quotes/signatures stripped
  body_text text,                                           -- extracted plain text (html→text), capped (cfg, default 256 KB)
  body_text_clean text,                                     -- quotes+signatures removed: used for AI & embeddings
  headers jsonb,                                            -- selected headers (List-*, Auto-Submitted, X-Mailer, Authentication-Results...)
  auth_results jsonb,                                       -- SPF/DKIM/DMARC parsed
  mime_tree jsonb,                                          -- BODYSTRUCTURE-like
  tsv tsvector,                                             -- weighted: A subject, B from/to names, C body, D attachment names/text
  raw_cached boolean default false,                         -- raw RFC822 present in raw_store
  ai_state jsonb default '{}',                              -- per-pipeline versions done: {"embed":"e5-v2","entities":"v3",...}
  year smallint not null,  -- partition key
  primary key (user_id, id, year), unique (user_id, sha256, year)
) partition by range (year);

create table message_locations (
  user_id bigint not null, mailbox_id bigint not null, uidvalidity bigint not null, uid bigint not null,
  content_id bigint not null, flags text[] not null default '{}', keywords text[] not null default '{}',
  modseq bigint, internal_date timestamptz, expunged_at timestamptz,
  year smallint not null,  -- partition key
  primary key (user_id, mailbox_id, uidvalidity, uid, year)
) partition by range (year);

create table threads (user_id bigint, id bigint, root_stable_key text, subject_norm text,
  first_at timestamptz, last_at timestamptz, message_count int, participant_count int,
  unread_count int, has_attachments boolean, primary key (user_id, id));

create table attachments (user_id bigint, content_id bigint, part_path text, filename text, mime text,
  size_bytes int, sha256 bytea, is_inline boolean, cid text, text_extracted text, tsv tsvector,
  year smallint not null, primary key (user_id, content_id, part_path, year)) partition by range (year);

create table addresses (user_id bigint, id bigint, email citext, display_name text, domain text,
  org_entity_id bigint, first_seen timestamptz, last_seen timestamptz, sent_count int, received_count int,
  is_self boolean default false, is_vip boolean default false, primary key (user_id, id), unique(user_id, email));
create table content_addresses (user_id bigint, content_id bigint, address_id bigint,
  role char(1) check (role in ('f','t','c','b','r')), primary key (user_id, content_id, address_id, role));

-- raw source: size-capped LRU cache of about 2 GB, evicted by last access (G-13). Text and metadata are always stored.
create table raw_store (user_id bigint, content_id bigint, codec text default 'zstd', data bytea,
  year smallint not null, primary key (user_id, content_id, year)) partition by range (year);
```

### User-owned layer

```sql
create table tags (user_id bigint, id bigint, name text, color text, icon text,
  imap_keyword text,                         -- keyword set by another client, imported read-only (G-03)
  parent_id bigint,                          -- tags may nest for display only
  unique(user_id, name), primary key(user_id, id));
create table content_tags (user_id bigint, content_id bigint, tag_id bigint, stable_key text,
  source text check (source in ('user','rule','ai','mcp')), created_at timestamptz,
  primary key(user_id, content_id, tag_id));

create table lenses (user_id bigint, id bigint, name text, icon text, color text,
  query_text text not null,                  -- canonical query language (05-search)
  query_ast jsonb not null,                  -- parsed, versioned
  sort text, group_by text, pinned boolean, position int,
  notify boolean default false,              -- badge / push when new matches
  last_viewed_at timestamptz, last_count int, primary key(user_id, id));

create table cases (user_id bigint, id bigint, name text, description text, status text,
  export_profile jsonb, created_at timestamptz, primary key(user_id, id));
create table case_items (user_id bigint, case_id bigint, content_id bigint, stable_key text,
  position int, note text, added_at timestamptz, primary key(user_id, case_id, content_id));

create table notes (user_id bigint, content_id bigint, stable_key text, body text, updated_at timestamptz,
  primary key(user_id, content_id));

-- app-only read state (G-03a): unread = no row here. The server's \Seen flag is stored but never used for unread.
create table read_state (user_id bigint, content_id bigint, read_at timestamptz, stable_key text,
  primary key(user_id, content_id));
```

### Taxonomies and classification

```sql
create table taxonomies (id bigint primary key, user_id bigint null,    -- null = global (admin-defined template)
  kind text check (kind in ('system','user','report')), name text, description text,
  multi_label boolean default true, version int default 1, model_profile text, created_from_report bigint);

create table categories (id bigint primary key, taxonomy_id bigint references taxonomies on delete cascade,
  path ltree not null,                       -- finance.invoices.disputed
  label text not null, description text,     -- description doubles as the LLM definition
  examples jsonb,                            -- few-shot positive/negative stable_keys
  rule_query text,                           -- optional deterministic rule in query language
  color text, position int, unique (taxonomy_id, path));
create index on categories using gist (path);

create table classifications (user_id bigint, content_id bigint, category_id bigint, stable_key text,
  source text check (source in ('rule','ai','user','mcp')),
  status text check (status in ('suggested','accepted','rejected')),
  confidence real, model text, prompt_version text, rationale text,       -- short "why" shown in UI
  created_at timestamptz, decided_at timestamptz,
  year smallint not null, primary key (user_id, content_id, category_id, year)) partition by range (year);
-- deepest-category search: join categories where path <@ 'finance.invoices'
```

### AI artefacts

```sql
create table content_chunks (user_id bigint, content_id bigint, chunk_no smallint, kind text, -- body | attachment | subject
  text text, embedding halfvec(768), model text, year smallint not null, primary key(user_id, content_id, chunk_no, year))
  partition by range (year);
create index on content_chunks using hnsw (embedding halfvec_cosine_ops);   -- one per year partition

create table entities (user_id bigint, id bigint, kind text,   -- person org amount date doc_id iban phone url tracking location product project
  canonical text, normalized jsonb, mention_count int, primary key(user_id, id), unique(user_id, kind, canonical));
create table entity_mentions (user_id bigint, content_id bigint, entity_id bigint,
  value_num numeric, currency char(3), value_date date, span int4range, confidence real, source text,
  year smallint not null, primary key(user_id, content_id, entity_id, span, year)) partition by range (year);

create table briefings (user_id bigint, scope text, scope_key text,  -- thread:<id> | synthesis:<query hash>
  input_hash bytea, model text, prompt_version text, body jsonb,     -- {bullets[], decisions[], questions[], files[], citations[]}
  created_at timestamptz, primary key(user_id, scope, scope_key, input_hash));
```

### Reports, exports, tokens, audit

```sql
create table reports (user_id bigint, id bigint, name text, definition jsonb, -- see 08-analytics
  taxonomy_id bigint null, schedule text null, created_at timestamptz, updated_at timestamptz, primary key(user_id,id));
create table report_runs (user_id bigint, id bigint, report_id bigint, status text, scope_count int,
  started_at timestamptz, finished_at timestamptz, result jsonb, error text, primary key(user_id,id));

create table export_jobs (user_id bigint, id uuid, kind text, format text, params jsonb, status text,
  progress real, file_path text, bytes bigint, expires_at timestamptz, created_at timestamptz, primary key(user_id,id));

create table api_tokens (id bigint primary key, user_id bigint references users on delete cascade,
  name text, prefix text, secret_hash bytea unique, scopes text[], restrictions jsonb,  -- {"lenses":[..],"mailboxes":[..]}
  expires_at timestamptz, last_used_at timestamptz, last_used_ip inet, created_at timestamptz, revoked_at timestamptz);

create table audit_log (id bigint generated always as identity, at timestamptz default now(),
  actor_user_id bigint, actor_kind text,     -- user | admin | token | system
  target_user_id bigint, action text, object text, details jsonb, ip inet, request_id text)
  partition by range (at);                   -- monthly partitions, retention configurable
```

## 5. Indexing highlights

- `contents (user_id, sent_at desc)`, the main list order. `(user_id, thread_id)`. `(user_id, from_domain)`. GIN on `tsv`. GIN trigram on `subject`.
- `message_locations (user_id, content_id)`, `(user_id, mailbox_id, uid)`. Unread is computed against `read_state` (G-03a), not against the server's `\Seen` flag.
- `classifications (user_id, category_id, status)`, plus `categories using gist(path)` for subtree queries.
- `entity_mentions (user_id, entity_id)`, `(user_id, value_num) where value_num is not null`.
- Facet counts come from pre-aggregated **rollups**, `daily_rollups(user_id, day, mailbox_id, from_domain, bundle, has_att, count, bytes)`. They are maintained incrementally by the sync worker so the timeline heatmap and the basic charts never scan raw rows.

## 6. Migrations and tooling

- **goose** migrations (SQL files) embedded in the binary. `frk migrate up` runs at start with an advisory lock.
- **sqlc** generates typed queries (pgx/v5). Dynamic search SQL is built by the search planner (`internal/search/plan`) with a whitelisted builder, never by string concatenation of user input.
- **River** (Postgres-native job queue) shares the database, so there's no Redis dependency.

## 7. Ignore state and rollups

```sql
-- user-owned: ignore rules and the per-message suppression state (see 06 §8)
create table ignore_rules (user_id bigint, id bigint, name text, query_text text not null,
  query_ast jsonb not null, active boolean default true, created_at timestamptz,
  primary key(user_id, id));

create table suppressions (user_id bigint, content_id bigint, stable_key text,
  rule_id bigint null,                       -- null when ignored manually
  kind text check (kind in ('ignored','rehabilitated')),  -- 'rehabilitated' is the exception that overrides a rule
  created_at timestamptz, primary key(user_id, content_id));
```

- The effective state of a message is: an explicit `rehabilitated` row wins, else an `ignored` row, else any active rule whose query matches. The planner evaluates the rule side incrementally when mail arrives, so the `suppressions` table only stores the result and the exceptions.
- **Rollups** (`daily_rollups`, §5) are the risk. They count everything, so a naive rollup would show ignored mail in analytics. Two options, and the spec uses the first: rollups carry a `suppressed` dimension (`daily_rollups(user_id, day, suppressed, mailbox_id, from_domain, bundle, has_att, count, bytes)`). Ignore and restore events adjust the affected days incrementally. Charts filter on `suppressed = false`, and the Ignored view reads the `true` side.
- Derived data for suppressed items is retained, not deleted (06 §8). It is hidden by the planner, not by missing rows.
