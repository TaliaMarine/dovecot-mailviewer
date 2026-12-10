# 31 — Decisions log

Answers from the grill session, in order. This file is authoritative: where a chapter differs, the decision here wins. Each row names the chapters that were updated, or that still need updating.

## Decisions

| Ref | Question | Decision | Spec status |
|---|---|---|---|
| G-02 | Compose and send mail? | Never. Viewer only. Reply and forward hand off to the user's mail client via `mailto:` with `In-Reply-To`. | applied (00) |
| G-03 | How far may the app change IMAP? | Read-only forever. No flags, keywords, moves, archive, delete or expunge. Tags, cases and rules live in the app. | applied (00, 01, 04 §7, 06, 07, 10, 12, 20) |
| G-03a | What does 'unread' mean? | App-only read state per user (`read_state`). The server's `\Seen` is never changed. | applied (03, 05, 20) |
| G-04 | Persona priority | Archivist first (search, facets, lenses, reading), then analyst, then investigator. | applied (00) |
| G-05 | Scale | Max 5 users. Mailboxes expected to grow past 1M messages. | applied (00, 03) |
| G-05a | Per-mailbox ceiling | Design for 5M messages in one mailbox. | applied (03 §2, 00 §5) |
| G-06 | IdP and group claim | Authentik. `groups` claim. | applied (01, 02, 10, 20) |
| G-07 | Dovecot credentials | Authentik signs the user into the app. The user enters their own Dovecot login and IMAP password in the app. No OAUTHBEARER, no master user in v1. | applied (02 rewritten, 20 P1) |
| G-07a | Password storage | Stored encrypted (AES-256-GCM, per-user key), so background sync and AI run offline. Changed password stops sync and prompts re-entry. | applied (02 §4, 03, 14) |
| G-07b | Dovecot version | 2.4.x. Passdb backend still open. | open (see Open items) |
| G-08 | Admin implies user | Yes. Admins also get own-mail features, and see only their own mailbox. | applied (02) |
| G-09 | Admin reads mail | Never. No break-glass feature. | applied (02, 11, 14, 20 P8) |
| G-10 | Dovecot admin scope | Operational only: who, kick, quota read, FTS rescan and index, force-resync. No account, password or quota writes. | applied (11) |
| G-11 | Shared folders | Shown live from IMAP. Not indexed, searched or classified in v1. | applied (00) |
| G-12 | Encryption at rest | Disk and volume encryption only (encrypted volumes and backups). Application-level encryption only for the stored password and secrets. Bodies and vectors stay plaintext for search. | applied (14) |
| G-14 | QRESYNC | CONDSTORE and ESEARCH now. QRESYNC later, behind the same `Reconciler` interface, once the upstream client supports it. | applied (04 §2) |
| G-13 | Raw cache | Fetch raw source on demand, with a size-capped LRU of about 2 GB. Text, metadata and vectors always stored. | applied (03) |
| G-16 | Postgres | CloudNativePG operator in the cluster, with automatic backups to object storage. PG 18 with pgvector and ltree. PG 19 is a P9 certification item. | applied (01, 14, 20) |
| G-17 | Deleted on server | Tombstone: metadata and hash kept, body and attachments dropped, marked 'removed from server'. Cases and notes stay intact. | applied (03 §3, 20 P2) |
| G-18 | Attachment text | Text extraction for PDF, DOCX, XLSX and text, plus OCR (tesseract) for scans, in a sandboxed job. | applied (01, 04, 14, 20 P2) |
| G-19 | Folders teach AI | Yes, as a one-click offer in P6. Never automatic. | applied (07 §7, 20 P6) |
| G-20 | AI hardware | llama.cpp runs outside the app, on an M1 Pro MacBook with 32 GB unified memory. Expected to be slow. | applied (01, 07, 20 P5) |
| G-20a | First AI capability | AI categories and reports first. | applied (20 P5 and P6) |
| G-20b | Classification trigger | Per report scope only. The estimated count and time are shown before the run starts. | applied (07, 08, 20 P6) |
| G-22 | Embed window | Everything: the whole archive. | applied (03 §2, 07 §4) |
| G-22a | Backfill strategy | Whole-archive backfill runs in a night window, accepted as weeks long. New mail is embedded first. | applied (07 §3, 20 P5) |
| G-26 | LLM backends | llama.cpp only, for now. The provider interface stays, so an OpenAI-compatible server can be added later. Cloud APIs are not supported. | applied (07 §2) |
| G-27 | Chat agent | Yes, later: a built-in assistant in P11, after P9. | applied (00, 20 P11) |
| G-28 | Team analytics | Personal only. Reports cover only the signed-in user's own mail. Sharing a report means sharing its aggregate numbers, with no messages or names. No cross-user queries. | applied (08 §9) |
| G-29 | Currency | No conversion. Totals and charts are summed per currency. | pending (08) |
| G-31 | PDF/A | Standard PDF now. PDF/A-2b is an option in P9 if an archive use case appears. | applied (09 §2, 20 P9) |
| G-32 | Full-mailbox export | Not in one click. Exports are always scoped to a search, lens, case or selection. | applied (09) |
| G-33 | Chain of custody | Nice to have. Signed manifest and `verify-export` in P9. | applied (09 §4, 20 P9) |
| G-34 | MCP reachability | Internal network and VPN only, with personal access tokens. OAuth resource-server mode stays in P8. | applied (10, 20) |
| G-35 | MCP writes | Opt-in `organize:write` scope, never pre-ticked. No mailbox-write scope exists. | applied (10, 20 P4) |
| G-36 | Design direction | Use the 'sorting room' direction. Clickable prototype of the main screen before P1. | applied (12 §1, 20 P0) |
| G-38 | Offline | No. Online only. | applied (12 §9, 20 P9) |
| G-39 | Mobile | Reading and search work well on a phone. Reports, taxonomy editing and admin are desktop-first. | no change needed (12 §3.4) |
| G-41 | Labs components | Use Vuetify labs components (command palette, heatmap) behind our own wrappers. An API break changes one file. | applied (01 §3, 12 §2) |
| G-40 | Keyboard scheme | Gmail-style, rebindable. | applied (12 §6) |
| G-40a | Write keys | Remove archive, trash, flag and move keys. Add `m` for app-only read state. | applied (12 §6) |
| G-42 | API style | Code-first with Huma. Spec generated from Go, TypeScript client generated from the spec. | applied (01 §3) |
| G-43 | Licence | AGPL-3.0. | applied (00) |
| G-44 | Team and time | One person, part-time. v1 cut line after P4. | applied (20 header) |
| G-45 | Deployment target | Kubernetes cluster. Helm chart deferred to P10. Cluster-ready from P0. | applied (01 §4, 20 P0) |
| G-45a | Dependency placement | Dovecot, Authentik and Postgres all run inside the cluster. | applied (01 §4) |
| G-01 | Name | **Franking**. Binary `frk`, token prefix `frk_pat_`, cookie `__Host-frk_session`. Avoid 'Pigeonhole' (Dovecot's Sieve plugin is named that). Trademark check still to do. | applied (everywhere) |
| P-1 | Signature feature | Timeline scrubber gets the polish budget. It needs no AI, so it ships regardless of AI timing. | applied (20 P2) |
| P-2 | Pre-mortem | The most likely failure is search not being good enough. | applied (05 §8, 00 §5) |
| P-2a | Search bar | Wanted message in the top 10 results, within 3 seconds, across a written question set. Gate before P3. | applied (05 §8, 20 P2) |
| P-3 | Cleanup suggestions | No. The app stays a viewer. | applied (00 §3) |
| P-4 | Time travel | Not in v1. Current state only. | recorded (no change) |
| ISO-1 | Isolation level | **Separate database per user**, one app process, one CloudNativePG cluster. RLS stays as a second layer inside each database. | applied (01, 02 §6, 14 §4). The same schema is applied to every user database (03 §2). |
| P-5 | Collaborative cases | Never. Cases belong to one user. | recorded (no change) |
| P-6 | Inverse inbox / 'what changed' home | **Rejected.** The app is a search and analytics viewer, not a 'what's new' feed. Landing page is not a digest. | applied (06 §6) |
| SRC-a | Archive import | Archives are loaded into Dovecot by an operator outside the app (for example `doveadm save`, LMTP or imapsync), and the app reads them like any mailbox. **No import feature in the app.** IMAP remains the only source of mail. | applied (00 §3) |

## Superseded earlier answers
- G-07 default 'oauthbearer' (grill text) → superseded by G-07.
- G-05 default '200 users × 1M' → superseded by G-05 and G-05a.
- G-37 languages (EN, FR, NL, DE) → superseded: English only.
- G-23, G-24, G-25 are effectively moot under English-only and read-only IMAP. Not asked.

## Spec changes still pending
None. P-6 (06 §6), SRC-a (00 §3) and IGN-3/IGN-5 (06 §8) are applied. G-29 is covered by the per-currency measure in 08 §2. "New since last view" stays a lens feature (05 §6).

## Open items (not yet decided)
- ~~Authentik back-channel logout support~~ **Resolved:** Authentik 2026.8.6 supports it (02 §1).
- **Trademark and domain check for "Franking"**: before anything is published (G-01).
- **Search question set** (P-2a): the user writes 30 to 50 real questions. Needed before P2 closes.
- **M1 Pro benchmark** (G-20, G-22a): before P5.
- **Embedding and chat models**: chosen by the eval harness after the benchmark (G-21). The model name "qwen3.8" that was mentioned could not be verified, so it stays out of the spec.
- **Grill list:** all questions answered, except G-21 (model choice), which waits for the M1 Pro benchmark. The three provocations P-4 to P-6 are answered too.

## Added in this round (ignore and isolation)

| Ref | Requirement | Spec status |
|---|---|---|
| IGN | Ignore: per message, per thread (mute), per query rule (live), with exceptions that restore single messages. Hidden everywhere (search, categories, analytics, AI, MCP, exports by default), never silent (visible count), findable in an Ignored view, reversible. | drafted (06 §8, 03 §7, 05 §9, 20 P2). Defaults pending the questions below. |
| ISO | Each user is strictly their own, like two separate apps that don't know each other. Includes: no shared caches with content-derived keys, llama.cpp prompt-cache reuse disabled for user content, admins see no content, and a two-user property test. | drafted (02 §8). Isolation level (logical vs one deployment per user) pending. |
| ISO-1 | Isolation level | **Separate database per user**, one app process. Each user has their own Postgres database and credentials. Deleting a user drops their database. Shared infrastructure only (app code, database server, llama.cpp process). | applied in principle (02 §8). Chapters 03 and 14 still need the per-user database layout. |

## Resolved in this round
- **G-07b (passdb):** `passwd-file`, managed by the existing `dovecot-usermanager` repo (a Secret mounted as a directory, `{SHA512-CRYPT}` hashes, Authentik OIDC, same cluster). Applied in 01, 02 §9, 11, 20 P0. dovecot-usermanager also shows that Authentik includes the `groups` claim with the `profile` scope, which resolves the groups-claim open item.
- **ACC-1 (resolved):** whoever can reset a Dovecot password can read that mailbox over IMAP. The usermanager admin group can therefore read all mail, which conflicts with G-09. Franking can only make it visible (stored password stops working, Dovecot login log). **Resolved:** admins may reset passwords. The app has no feature for reading another user's mail (G-09 restated). Password-based access stays a documented, accepted capability of the usermanager admins.
- **ACC-1 answer:** admins may reset Dovecot passwords freely. **Conflict:** this means an admin can read any user's mail over IMAP, which contradicts G-09 ("admins never read mail"). The spec's statements that admins never read mail (00 §2, 02 §2, 02 §9, 11) stay marked as conflicting until the next question is answered.
- **G-09 restated (answer to the conflict):** "Admins do not read email directly. The app has no feature to read another user's mail. Admins control passwords, so they can reach a mailbox outside the app; that's accepted." Applied in 00, 02 §2 and §9, 11.

## Ignore decisions (IGN)
| Ref | Question | Decision | Spec status |
|---|---|---|---|
| IGN-1 | Where is ignored mail hidden? | Everywhere: search, categories, analytics, AI, MCP and exports. It appears only in the Ignored view. | 06 §8 already says so (applied) |
| IGN-2 | Delete derived data on ignore? | No. Hide and keep derived data, so restore is instant and nothing is reprocessed. | 06 §8 and 03 §7 already say so (applied) |
| IGN-3 | Rule scope and confirmation | Rules show a preview (match count and sample subjects), then the user confirms. The confirmed rule applies to history and to new mail. | to add to 06 §8 |
| IGN-4 | Hidden-count visibility | Notice only in the Ignored view. No notice in normal search or lists. Trade-off recorded: a hidden item can be missed. Mitigation: the Ignored view is searchable. Revisit if it causes missed mail. Applied in 06 §8 (this replaces the earlier "never silent" draft). | applied (06 §8) |
| IGN-5 | Deleting a rule | Restores what the rule hid, except messages ignored by hand or restored as exceptions. Applied in 06 §8 (to add). | pending (06 §8 wording) |

## Dev stack (P0)

Decisions made while building `deploy/dev`. They are choices of tooling, not product decisions.

| Ref | Decision | Why |
|---|---|---|
| DEV-1 | Images are pinned: `dovecot/dovecot:2.4.5-root`, `ghcr.io/goauthentik/server:2026.8.6`, `chromedp/headless-shell:158.0.8127.37`, `pgvector/pgvector:pg18`. | Authentik 2026.11.0 was two days old, so the newest release at least two weeks old was used. Bump deliberately, then rerun `task dev:check`. |
| DEV-2 | The seeder loads with IMAP `APPEND` and the original date, not LMTP. | LMTP stamps delivery time. See 20, P0. |
| DEV-3 | Dovecot logins are full addresses, `alice@franking.test`, as dovecot-usermanager writes them. Passwords are generated per checkout into `deploy/dev/.env` (gitignored), never committed. | Matches production naming without sharing secrets. |
| DEV-4 | In dev the app must reach Authentik as `http://localhost:9000`, not `127.0.0.1`. | Authentik derives the issuer from the request host, so a mismatch fails ID token validation. |
| DEV-5 | The Authentik `profile` scope carries the `groups` claim. Verified: alice gets `["mail-users"]`, bob `["mail-admins"]`, carol `[]`. | Confirms the role mapping in 02 §2 with the real IdP. |
| DEV-6 | Authentik 2026.8.6 runs without Redis. | PostgreSQL is its only dependency, which keeps the dev stack to one database server. |
| DEV-7 | The dev Chromium container is not network-isolated. | The PDF renderer disables JavaScript and the network per job (01 §3). That is tested in P3, not here. |
| DEV-8 | The Authentik provider's invalidation flow is `default-invalidation-flow`, so signing out of Franking also ends the Authentik session. | `default-provider-invalidation-flow` only shows "you've logged out of the app" and leaves the SSO session open, so the next visit signs you straight back in. On a shared computer, "sign out" must mean signed out, and the deny page needs it for "use a different account". Anyone who prefers app-only logout can switch the flow. It also logs the person out of other apps on the same Authentik, such as dovecot-usermanager. |
| DEV-9 | The end-to-end sign-in suite types into Authentik's login page and clicks its submit button, rather than filling fields and pressing Enter. | Its fields are web components that only register typed input, and `fill` followed by Enter submits before the component has seen the value. |

## Sign-in and sessions (P1, auth slice)

| Ref | Decision | Why |
|---|---|---|
| AUTH-1 | Identity (`users`, `user_secrets`, `sessions`, `audit_log`) and River live in the control database. Mail and everything derived from it go in per-user databases (ISO-1), which come with the mail data in P2. | A user must exist before there is a mailbox to put in a database of their own. |
| AUTH-2 | Sign-in state is a sealed cookie, not server state. | Any replica can finish a sign-in, and nothing needs cleaning up. |
| AUTH-3 | Groups are re-read from the IdP with the refresh token every 15 minutes. An outage is tolerated for an hour past due, then the session ends. A 4xx from the IdP ends it at once. | Removal from a group must take effect without waiting for the 7-day absolute timeout, and a short IdP outage must not sign everyone out. |
| AUTH-4 | Back-channel logout (`POST /auth/backchannel-logout`) is tested against a fake IdP and against the real Authentik: ending a user's Authentik session ends their app session. Authentik's logout token carries `sid` (the same hash as in the ID token) and `sub`, and its `typ` is `logout+jwt`. | Authentik's worker, in a container, must reach the app on the host. Docker Desktop provides `host.docker.internal`; Lima-based runtimes (Rancher Desktop, Colima) do not and use `192.168.5.2`. `setup.sh` detects it into `FRK_BACKCHANNEL_URL`. In a cluster the URL is the app's service address. |
| AUTH-5 | The migration takes a Postgres advisory lock. | Two replicas starting together collided on `CREATE EXTENSION` and on River's schema. Tested with eight concurrent migrations on fresh databases. |
| AUTH-6 | Rate limits: 20 requests/s per address overall, and a stricter limit on `/auth/*`. Both are configurable. Probes and `/metrics` are exempt. `X-Forwarded-For` is believed only from `FRK_TRUSTED_PROXIES`. | Blunts password guessing against the IdP redirect and runaway scripts, without letting a client choose its own identity. |

## Mail read path (P1)

| Ref | Decision | Why |
|---|---|---|
| MAIL-1 | The app reads through one package, `internal/imap`, and a source-level guard keeps it read-only (04 §7). The dev seeder is the only other user of the IMAP client and is unreachable from the server. | G-03: the app never changes mail on the server. |
| MAIL-2 | Only a refusal about the credentials is a "wrong password". Other login refusals (connection limit, server busy) are `503 mailbox-server-busy`, with the server's text, and mark nothing. | Found by a test: the first version treated Dovecot's `NO [LIMIT] Maximum number of connections` as a wrong password, which would have locked a user out of a working mailbox. |
| MAIL-3 | Dovecot must not auto-create folders (`mailbox_auto`). Found when a test that asked for a folder that does not exist found it created. The dev config no longer sets it. | A read-only client cannot be read-only against a server that writes when asked to look. |
| MAIL-4 | Validation errors never carry input (`huma.NewError` is wrapped). | Huma echoes the offending value, and a stray extra field echoed the whole body, password included. |
| MAIL-5 | The list is SORT (REVERSE ARRIVAL) with UIDs cached for 30 s per user, folder and state; the cursor carries UIDVALIDITY, the last UID and the position. First page of a 10,000-message account: 15 ms at p95 even uncached, against the 1.5 s bar. | Spec 20, P1 acceptance. |
| MAIL-6 | Messages are parsed with go-message (charsets: ISO-8859-x, Windows-125x, Shift_JIS, GBK tested) and sanitised with bluemonday 1.0.27 plus a second pass that re-validates every `style` attribute on the text actually emitted. Remote images are blocked and counted; see MAIL-10 for how a reader may allow them. | bluemonday hands its value handler a normalised copy of CSS (escapes removed) but emits the original: a fuzz run found `color:\28` getting through. |
| MAIL-7 | The message frame (sandbox without `allow-scripts`, CSP with `script-src 'none'`, link handling) lives in one module (`web/src/mail/frame.ts`), and a test requires every `<iframe>` to bind its sandbox constant. | The prototype reader and the live reader must not drift. |
| MAIL-8 | Read state is still the server's `\Seen`, unchanged. The app-only read state (G-03a) needs the per-user database and comes with P2. | Honest: the unread dot is the mail server's, and the sidebar says so. | **Superseded by READ-1 to READ-4.**
| MAIL-9 | Identity lives in the control database; an app user connects any Dovecot login whose password they know. | The password is the proof of ownership. |
| MAIL-10 | Remote images load only on the reader's choice, once ("Load images") or for a sender ("Always load images from…"), and only through the server's proxy: the browser never contacts the sender's server. Proxy links are sealed, bound to one user and expire after 30 minutes. Trusting a sender is stored lower-cased per user (limit 1000) and audited. Until the per-user databases exist (P2) `image_senders` lives in the control database. | Mail from the sender's own server tells them when and where a message was opened. Through the proxy they learn only that it was opened, and that from this server. The SSRF guard resolves once and dials the checked address, and every redirect is checked again. Mutation tests cover: user binding, expiry, the default of blocking, trusted-sender handling, link-time URL checks, the CSP source and the response headers. |

## Per-user databases (P2)

| Ref | Decision | Why |
|---|---|---|
| DB-1 | Each user gets a database and a role of their own, made the first time they need it (`internal/userdb`). The control database records the names and the role's password, sealed under the user's data key. The role is not a superuser, cannot create databases or roles, and nobody else may connect to its database. Provisioning is repeatable from any halfway point, under an advisory lock per user, and the recorded names win over the configured prefix. | ISO-1. One server, many users: a crash or a second replica must never leave a user without a database or with two. A changed prefix must never create a second, empty database. Tests: connections from every other role are refused, half-made states are finished, three processes asking at once make one database. |
| DB-2 | The user schema carries a one-row `owner` table instead of a `user_id` column on every table. It is checked when a pool is opened and cannot be updated, deleted or doubled. | The spec's per-row `user_id` would be written by the same code that picks the database, so it could not catch a mix-up of credentials or of a restored dump. The owner row can. |
| DB-3 | Trusted senders (`image_senders`) moved from the control database to the user's own database. | It is user-owned data. It was the first thing to need the layer, and proves it end to end. |
| DB-4 | The spec's year partitioning of `contents`, `message_locations` and the like is **not** applied yet. The sizing in 03 §2 is an estimate that P2 is to measure; it will be measured at 100k and 1M seeded messages, and the tables partitioned if the numbers ask for it. | Partitioning forces `year` into every key and makes cross-year duplicates possible. A user database is rebuildable from IMAP, so adding it later costs a re-sync, not data. |
| DB-5 | `FRK_USERDB_REVOKE_SHARED` (off by default) closes `postgres` and `template1` to the users' roles. | On a server that other applications use, revoking a right they rely on would break them. On a dedicated server it should be on. |

## Sync (P2)

| Ref | Decision | Why |
|---|---|---|
| SYNC-1 | A pass over a folder compares the server's UID list with the index's and fetches the difference, newest first, in batches that are each a transaction. There are no per-mailbox checkpoints. | Any state that must be kept in step with the data can drift from it. The difference is always right: a pass can be stopped anywhere, repeated, or run twice, and tests stop it after any batch. |
| SYNC-2 | A message is identified by its Message-ID (a hash of date, sender, subject and size when there is none), not by folder and UID. Copies are rows in `message_locations`. A message with no copy left on the server becomes a tombstone that keeps its metadata. | Moves, copies and a UIDVALIDITY reset must not lose what a user attached to a message (03 §3, G-17). |
| SYNC-3 | Background reads use a second IMAP pool, with its own connection per user, and the same handling of refused logins as the interactive one: a wrong password is never retried and the job is cancelled. | A first sync can take a long time; it must not queue behind, or in front of, the user's clicks. |
| SYNC-4 | Sync jobs run on their own queue (four at once), are unique per user and folder while waiting or running, and a poll every two minutes backs up everything else. The poll also covers mail the (not yet built) watcher misses. | Dovecot must never be overloaded (04 §1); a refresh while a pass runs must add nothing. |
| TXT-1 | The text pass runs after a folder's metadata, for the messages whose text is not read yet, newest first, and reads each message once. It downloads the whole source with `BODY.PEEK[]`, in batches held under 8 MB of raw source. | Reading a body must not mark it read on the server (G-03). The batch budget bounds memory, since the whole batch is in memory at once. Fetching only the text parts through BODYSTRUCTURE would save bandwidth on mail with large attachments; it is left for later. |
| TXT-2 | A message larger than 10 MB is not downloaded. It is listed with no text and the note "too large", and it stays searchable by subject and people. A message that cannot be parsed at all gets the note "unreadable". Neither is retried. | A 10 MB cap keeps one hostile message from costing more than it is worth. A note, rather than a retry, stops a broken message from being downloaded on every pass. |
| TXT-3 | The text is plain text: the text/plain part, or the HTML part with scripts, styles, the head and templates left out. At most 256 KB per message, with NUL bytes and invalid UTF-8 removed. The snippet skips quoted lines. | The database cannot store NUL bytes, and a hostile message can contain them. Script and style text is not what a person reads, so it is not indexed. Quotation and signature removal in full (05, 04 §5) comes with the AI work. |
| TXT-4 | Two vectors per message, kept by a trigger so that every change to a row (the metadata, the text, a tombstone) leaves them right: `tsv` (english, subject A, people B, body C) and `tsv_exact` (simple, unaccented: invoice numbers and other tokens the stemmer would change). | The vectors cannot drift from the text when the one code path that writes them is the trigger. The exact vector is the one the spec asks for (05 §4). |
| TXT-5 | A tombstone drops its text and snippet and keeps its metadata and hash (G-17). Search returns only messages with a copy on the server, in folders the user has not left out of the index. | A removed message must not come back in search, and a note or case must still be able to say what it was. |
| QL-1 | The query language of 05 §1 is parsed by `internal/search/query`: a Pratt parser, with OR binding tighter than an implicit AND, AND and OR in capitals only, and a leading minus to leave a term out. The AST is versioned (`v: 1`). Every parenthesised part is a node, so printing gives back the same tree. Errors carry the character they start at. | A stored query (a lens, a report scope) must read back as the query its author wrote. Parentheses kept as nodes make print-then-parse the identity, which a test and a fuzz target check. |
| QL-2 | The parser knows the grammar, not the meaning. The planner refuses, at the place they were written, the fields the data model has but nothing fills yet (`bcc:`, `tag:`, `lens:`, `thread:` and the rest), `has:` values other than `attachment`. | A search that finds nothing because it cannot look is worse than one that says so. |
| QL-3 | The planner produces one statement with every value as a parameter. ILIKE wildcards in values are escaped, so `%` and `_` match themselves. | The query text is the user's input. Tests try injection strings and wildcards; a mutation that removes the escaping is caught. |
| QL-4 | `after:` and `before:` read the arrival date (`received_at`), since the Date header is not always sane. `date:` takes a year, a month or a day. `newer:` and `older:` take 30d, 3w, 6m or 2y from now. All dates are UTC for now. | The user's timezone is stored in the identity schema but not yet read into the index. Arrival is always present. |
| QL-5 | Words that are not under a minus rank the results, through the english and the exact vectors. A `word*` matches the start of a token in the exact vector only. The best match comes first, then the newest. | Ranking is about what the person wanted to read first; negated words are not what they wanted. Prefixes need the exact vector to stay simple. |
| QL-6 | `subject:`, `body:`, `from:`, `to:`, `cc:`, `participant:` and `list:` are substring matches (ILIKE). `from:` and `to:` also match an address exactly with an `@`, and a whole domain with a leading `@`. | The contains match is what people type. These are unindexed for now and are measured below. |
| SEARCH-1 | Search is `GET /api/v1/search?q=…`, run in the user's own database. It is superseded by QL-1 to QL-6: the first version took the words of `websearch_to_tsquery` only. | The query language is the search box. |
| SEARCH-2 | The sync status reports `text_pending` per folder and counts it as "still indexing", so the notice does not claim the index is finished while bodies are still being read. | The search results would quietly miss words until the text pass ends. The notice must not say otherwise. |
| SEARCH-3 | Measured on alice's 10,000 messages after `ANALYZE`: 2 to 25 ms per query for the forms above, and 16 to 25 ms for the ones that rank. Before `ANALYZE` the same queries took up to 165 ms, because the planner had no statistics for a fresh database. Not measured: 100,000 and 5,000,000 messages, where the unindexed `ILIKE` on subject, body and people will grow with the table. | The P2 bar is 300 ms at 100,000 messages. The number here is for 10,000, and the next measurement must be at 100,000 before the bar is claimed. |
| FAC-1 | Facets are disjunctive (05 §5): each facet counts the query with its own top-level term taken out. The folder facet leaves out `in:`, the attachment facet leaves out `has:`, and the timeline leaves out the date terms. A filter inside an OR is kept, as written. | Choosing one folder must not make the others vanish from the list. A test removes the folder filter in a mutation and it fails. |
| FAC-2 | `GET /api/v1/search/facets` and `GET /api/v1/search/histogram` take the query so far, which may be empty (everything). Query errors come back with the same positions as search. | The facet rail and the timeline are driven by the same query box, so they must read the same language. |
| TL-1 | The timeline's density is a count per calendar month (UTC) of the matching messages, oldest first. Months with no mail are left out, and the frontend fills them in. | Months are the grain the scrubber can drag over at 5 million messages without a scan per day. Filling gaps in the client keeps the response small. |

## Operations (P0)

| Ref | Decision | Why |
|---|---|---|
| OPS-1 | Master-key rotation re-wraps the per-user data keys and nothing else. The server takes a primary key (`FRK_MASTER_KEY_FILE`) and, only while rotating, earlier keys it can still open with (`FRK_MASTER_KEY_PREVIOUS_FILES`); every sealed value names the key that sealed it. `frk keys rotate` writes each user with a compare-and-swap, is safe to repeat and to interrupt, leaves any key it cannot open untouched and exits non-zero. `frk keys status` never says the old key can go while data sits under a key the server does not have. | Rotation without downtime and without anyone re-entering a mailbox password. A rotation that can overwrite a concurrent change, or that hides a failure, is worse than none. Tests include: a row changed between read and write, keys that cannot be opened, a wrong or lost key, and the operator's procedure through the real command. |
| OPS-2 | The web app is built into the binary (`internal/webui`, `go:embed`) and served from memory: hashed assets cached for a year, gzip, ETags, index.html always revalidated, the app's routes answered with the app, a missing file is a 404, the server's own `/api/` and `/auth/` prefixes never answered with the app. Content types come from a table in the code, not from the system. The files of the app do not use the API's rate-limit allowance. The Vite dev server still serves the app in development. | A single file to deploy, nothing to read from disk (read-only root filesystem), and the same bytes in production as in the browser tests (`task e2e:embedded` runs the whole real-stack suite against the built binary). |
| OPS-3 | Every response carries `nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, `COOP: same-origin` and a restrictive `Permissions-Policy`; the default policy is `default-src 'none'; frame-ancestors 'none'` so an API answer can never act as a page; HSTS only when `FRK_BASE_URL` is https. The app's own page has its policy (scripts from this origin only, no eval, no framing); handlers may set their own (attachments). | Defence in depth around the sanitiser and the sandboxed frame. The real-stack suite fails if the page violates its own policy. |
| OPS-4 | The container image is distroless static, non-root (65532), with one binary and a `HEALTHCHECK` that is the binary itself. It is run read-only, without capabilities and with no new privileges. `task image:check` proves those properties on a running container, including the process's real uid and capabilities, an empty `docker diff`, no secret in debug logs, clean exit on SIGTERM, and a refusal to start without a good master key. The server checks the master key before it touches the database. | The properties are claims until something fails when they stop being true. The key check moved earlier because the image check found that a missing key was reported only after the database connection and migrations. |
| OPS-5 | The restore drill (`task drill:restore`) restores a dump into a fresh database and proves it matches, that the master key opens every stored secret, that the app starts on it with migrations off, that a wrong key is refused, and that rotation works on the restored real data. It fails on a database with no stored mailbox password. The recovery from a lost master key (`frk keys reset`) is not built. | A backup is only a backup once a restore has been seen to work, and the key is part of it. |

## Search screen (P2)

| Ref | Decision | Why |
|---|---|---|
| UI-1 | The search runs when the person presses Enter, not as they type. A refusal from the server is shown under the box, with its character position. | A half-typed query would hit the server and the screen with results that mean nothing yet. The server's own words say where a query went wrong. |
| UI-2 | While a search is on, the facet rail replaces the folder list, and the timeline sits above the results. Choosing a folder or an attachment filter edits the query; a timeline bar sets `date:yyyy-mm`. | The facets are where the matching mail is; the folders come back when the search is cleared. The query is the only state, so every control is the same text edit. |
| UI-3 | The timeline is one series in the accent colour with no legend (its heading names it). Bars are capped at 24 px with a 2 px gap; the peak month is labelled; months with no mail are skipped by the arrow keys; a table of counts sits under it. | The skill's chart rules (one series, selective labels, a table view). Dragging to scrub is not built: a click chooses a month, and the keyboard moves between months. |
| UI-4 | The query lives in the address (`?q=`), so reload and back restore it. A query in the address is not run a second time if a search has already started. | The address is the state people expect to keep. The second run came from the folder load finishing after the person had searched, and it superseded their search (found by an end-to-end test that failed in the full run only). |
| ERR-1 | A request that the client abandons is answered with 499 and logged at debug level, not as an internal error. | The page moves on all the time; those were logged as errors and returned 500 to nobody. |

Open items from this screen are recorded under DISC-1 below.

## Ignore, implementation (P2)

Decided while building 06 §8. IGN-1 to IGN-5 above are the product decisions; these are how they are built.

| Ref | Decision | Why |
|---|---|---|
| IGN-6 | Rules are evaluated when a query runs, not stored as a materialised suppression table. The table holds only the manual ignores and the exceptions. A rule therefore applies to history and new mail alike, and deleting it un-hides exactly what it hid. | Nothing to keep in step. The spec's incremental table (03 §7) is the option to take when the 100,000-message measurement asks for it. |
| IGN-7 | One predicate in the planner decides visibility (`visibility`, plan.go): hidden means a manual ignore or a matching active rule, unless there is an exception. Every query, count, facet and timeline adds it. `is:ignored` and `in:ignored` switch a query to the hidden view. | The choke point of 06 §8, written once. A test removes it and four tests fail. |
| IGN-8 | A rule may not use `is:ignored` or `in:ignored`, and is refused with the reason. | A rule is what hides mail; it cannot depend on what is hidden. |
| IGN-9 | Restoring a message that a rule still matches creates an exception. Ignoring a message again removes the exception. | A restore that the rule immediately undid would be a button that does nothing. |
| IGN-10 | Folder lists are filtered by a lookup into the index (`in:ignored in:<folder>`), with no change to the IMAP read. The copy shown for a message in two folders is the copy of the folder the query names. | A hidden message must not stay in its folder, and the folder's own list needs to know which copies to drop. Only 200 hidden messages per folder are looked up; beyond that they show. |
| IGN-11 | A kind of folder (`in:archive`) matches the folder with that special use, or one called that. | A folder called Archive that is not flagged was not found. |
| IGN-12 | Every ignore, restore, rule creation and rule deletion is written to the user's own `activity` table (in their database), with the rule's query and the counts. | 06 §8 asks for an activity log the person owns. Nothing is written to the control database. |
| IGN-13 | The Ignored view is the only place that shows hidden counts. The rail and the results show nothing about hidden mail except inside that view. | IGN-4. |

Not built yet: `include:ignored` (05 §9), `ignored:rule:<name>` and `is:rehabilitated`, editing a rule (its preview repeats for the changed matches), lenses, reports, AI, MCP and exports, which must all honour the same visibility when they exist. The live folder list (IMAP) is filtered only by the lookup in IGN-10, and only up to 200 hidden messages per folder.

## Disconnect

| Ref | Decision | Why |
|---|---|---|
| DISC-1 | Disconnecting the mailbox keeps the index. Search keeps answering from it. | Decided by the person: "Keep". The index is their data and rebuilding it costs a full sync. |

## Lenses (P2)

| Ref | Decision | Why |
|---|---|---|
| LENS-1 | A lens is a name and a query, nothing more yet. Its count, what is new and its sparkline are worked out when asked for, through the same planner as a search. | A lens that is only its query cannot go stale, and it shows exactly what the planner shows: ignored mail is never in a count. The spec's compiled Go predicate with live updates (05 §6) is an optimisation for later; counts are read again every minute. |
| LENS-2 | Opening a lens puts its query text in the search box and runs it. A lens is referred to by name in another (`lens:"Acme"`, without regard to case), and a lens that refers back to itself, directly or through others, is refused with the chain (`a → b → a`). | The query stays visible and editable (00 §3). Cycles are found where the lens is saved, and again where it is planned, so a refused edit changes nothing. |
| LENS-3 | A lens may not show hidden mail (`is:ignored` and `in:ignored` are refused), and an ignore rule may not refer to a lens. | 05 §9: lenses never include ignored mail unless they say so, and `include:ignored` is not built. What a rule hides must not change because a lens was edited elsewhere. |
| LENS-4 | "New" counts the messages that arrived after the lens was last looked at. Making a lens, or opening it, counts as looking. The sparkline is arrivals per week over the last 12 weeks, this week last, by the arrival date. | Arrival is always present; the Date header is not. |
| LENS-5 | Of the spec's eight templates, three are offered: Attachments this month, Large mail, and Flagged (a simple one added here). The others (Needs reply, Waiting on others, VIPs, Receipts, Security alerts, Newsletters I never open) need reply tracking, VIPs or bundles, which do not exist. A test makes every offered template and counts it. | A template that cannot work must not be offered. |
| LENS-6 | A lens that cannot be planned (it refers to a lens that was deleted or renamed) is listed with its reason and zero counts, and the others are unaffected. | One broken lens must not hide all the rest. |

Not built: the lens diff ("12 new since Tuesday · 3 left the lens", which needs a snapshot of who was in the lens), presentation (sort, grouping, icon, colour), pinning and ordering, notifications, counts that update as mail arrives (the watcher and SSE do not exist), and a screen to rename a lens or change its query (the API does both).

## Read state (P2)

| Ref | Decision | Why |
|---|---|---|
| READ-1 | A message is read when it has a row in `read_state`; unread is no row (03 §3, G-03a). The server's `\Seen` is stored and shown nowhere as read, and never written. There is no starting point: mail the app has never opened is unread, however long it has been `\Seen` on the server. | The spec says so literally. It means a freshly connected mailbox starts all unread. See the open question below. |
| READ-2 | Opening a message reads it, in the app. `m` toggles it, and the reader has a button. | The usual meaning of "read". The spec fixes the key (12 §6), not the default. |
| READ-3 | The planner answers `is:read` and `is:unread` (so lenses can use them), and search results say whether each hit is read. The folder list asks the index for a page's read state in one request. | One definition of unread everywhere the screen shows it. |
| READ-4 | An answer from the server about a message's read state is applied only if the message was not written after the question was asked. | A search that was slow could return after a click and undo it. Found by an end-to-end test that failed in one run. |
| READ-5 | The unread counts in the folder list (the numbers beside INBOX and the others) are still the server's `\Seen` counts, and the note under the list says so. They can differ from the unread dots. | Those counts are the mail server's own state. App-only counts need a per-folder count from the index, which is not built. |

Decided by the person: read and unread are not important for this archive, so the defaults stand. Mail starts unread (READ-1, no baseline), and opening a message marks it read (READ-2). Re-marking as unread is in the UI but low priority.

## Watch (P2)

| Ref | Decision | Why |
|---|---|---|
| WATCH-1 | One connection per connected user waits on one folder (IDLE), so a change reaches the index in seconds. The folder is `FRK_WATCH_FOLDER` (default `INBOX`); `none` turns the watch off, so every folder is read by the poll alone. Other folders are covered by the two-minute poll either way. | IDLE is standard everywhere and needs no server-side change. Every folder would need one connection each, or NOTIFY, which the client library does not yet offer. |
| WATCH-2 | A change does not queue a pass directly: a burst is settled for half a second, then one pass is queued on the sync queue. The pass is the same unique job the poll uses. A connection is followed by one pass, so changes made while it was down are caught up. | A delivery of many messages must not queue many passes. |
| WATCH-3 | The watch is started on worker instances only, and reads the same list of users as the poll. A user whose password is known to be failing is not contacted; the database is checked every five minutes, so re-entering the password takes effect without a restart. | The password rule of 02 §3 holds for every connection the app opens, not just the pooled ones. |
| WATCH-4 | The watch only reads: EXAMINE and IDLE. The guard's allowlist names IDLE deliberately, and its self-test now probes with an unlisted command. | The read-only rule (G-03) is the guard's job. Adding a command to it must be a visible decision. |

Measured on the dev stack: a message appended while the watch waits is in the index in 652 ms (bar: 5 s). Breaking the change notices makes the test fail.

## Threads (P2)

| Ref | Decision | Why |
|---|---|---|
| THREAD-1 | Conversations are built by the app across all folders, from `Message-ID`, `In-Reply-To` and `References`: each message is joined to the messages it names, in order, and a message that is not in the index still joins the ones that name it. Messages that name nothing are joined on their normalised subject when they are within 30 days of each other. A thread's id is its lowest member id, so it stays when messages arrive. | The spec (04 §3). The result is the one JWZ threading gives for these headers; a union of names is simpler than building and pruning a tree, and the app never needs the tree's shape. |
| THREAD-2 | All threads of a user are rebuilt after a folder pass that added messages, or when any message has no thread, and only the rows that changed are written. | Cheap next to a pass at 100,000 messages, and it covers indexes made before threads existed. It makes the first full sync slower: see the measurement below. At 5,000,000 messages it will need to be incremental. |
| THREAD-3 | `thread:<id>` lists a conversation, so the conversation view is an ordinary search (with facets, timeline, ignore and lenses). Search hits carry their thread id, and the reader offers "Show the conversation" when it has one. | One mechanism for every view of messages. |

Not built: the thread view with collapsed read messages, grouping results by thread, `is:thread-starter`, the threads table's participant count, and the folder list knowing the thread of its rows (only search results offer "Show the conversation").

## Scale (P2)

| Ref | Decision | Why |
|---|---|---|
| SCALE-1 | The 100,000-message measurement (`task seed:load`, `task test:scale`) is opt-in and runs alone, after `VACUUM ANALYZE`. Measured: first sync with text and threads 64 s (1,572 messages/s, bar 300/s for metadata); keyword with two facets p95 48 ms (bar 300); the timeline p95 111 ms (bar 200); a phrase query p95 247 ms; `from:` with a date and no hits p95 75 ms; with a rule and a lens 14 ms. | A timing test inside the ordinary suite competes with the other tests and fails for reasons that are not the code's. VACUUM matters: without the visibility map the timeline reads the whole table (55,000 pages) and takes 200 to 230 ms. A real database is vacuumed by autovacuum within minutes of a large load, so this is the number a person gets. |
| SCALE-2 | Threads are rebuilt after every folder pass that adds messages, which costs about 15 s of the 64 s first sync at 100,000 messages. | Simple and correct. Rebuilding once per user pass, or incrementally, is the fix when it matters; at 5,000,000 messages it will. |

Not measured: 5,000,000 messages (decided to skip for now), and the phrase query, which is close to 300 ms and is reported but not asserted.

## Attachments, autocomplete and the timeline drag (P2)

| Ref | Decision | Why |
|---|---|---|
| ATT-1 | The text pass reads each message's attachments (not its inline pictures) and records them: name, type, size, and a note when no text was read ("too large", "unreadable", "no text reader for this type"). The names and the text, at most 256 KB, are part of the message's search vectors at the lowest weight. One unreadable attachment never costs the message: it is indexed without it and found by its name. | G-18. A word inside an invoice PDF finds the message it came with. |
| ATT-2 | Readers: plain text, DOCX and XLSX in Go (the text of the document, and the strings and numbers of the sheets, where amounts are); PDF through `pdftotext`, found on the PATH or at `FRK_PDFTOTEXT`. With no PDF tool, PDFs are listed with the note "no PDF text reader is installed". | The three Office and text readers need no dependency. A PDF reader in Go is a large and unmaintained choice; poppler is the standard tool, and it belongs in the worker's environment (P10 packages it). |
| ATT-3 | Every limit is hard: 20 MB per attachment, 128 KB of text each, 32 MB per file inside a DOCX or XLSX once uncompressed (zip bombs), 20 sheets, and for PDFs a 20 s timeout, no shell, a fixed argument list, a directory of its own, a cleared environment, and capped output. A tool that hangs is cut off after the timeout plus half a second, whatever its children hold open. | The input is whatever a stranger attached. Tests: a zip bomb, a tool that never ends, and one that never stops writing. |
| ATT-4 | Messages indexed before attachments were read are read once more by the text pass, then marked read. `has:pdf`, `has:image`, `has:docx`, `has:xlsx` and `filename:` (with `*` and `?`) are answered from the attachment records. `attachment:` (words in attachments only) is not built: attachment words are found by an ordinary search. | The status counts those messages as waiting, so the "still indexing" notice stays on until they are done. |
| ATT-5 | OCR is a job of its own: see OCR-1 to OCR-4. | G-18 puts OCR in its own rate-limited job. |
| ATT-6 | An attachment is "inline" (a picture embedded in the message, left out of the index) only when the message's HTML refers to its Content-ID. A Content-ID alone, or `Content-Disposition: inline` alone, does not make a part inline. Migration 00011 makes the text pass read once more every message that has attachments. | The first real archive had every attachment with a Content-ID skipped, which is what Outlook gives to the PDFs and documents it attaches: they were never read, OCR'd or listed. Found because a gate question about a scanned PDF could not be answered, and `frk eval why` showed the message had no attachment recorded. |
| OCR-1 | A picture (PNG, JPEG, TIFF, GIF, BMP of at least 4 KB; smaller ones are icons and say "too small to hold text") and a PDF with no text layer are recorded by the text pass with the note "waiting for OCR". The note is the state: the OCR job reads exactly the attachments that carry it, and clears it. | One column, no second state to keep in step. It is found by a partial index. |
| OCR-2 | The `ocr` queue has one worker, so one tesseract runs at a time across all users; a job reads a user's waiting attachments newest first, 8 messages at a time. It is queued when a pass read new text, and by the 2-minute poll for everyone, so what is left after a stop or a tool installed later is picked up. | G-18 asks for a rate limit. One core is what an archive can spare, and the first sync is not made to wait for it. |
| OCR-3 | The job fetches the message again (attachments are not kept), reads each waiting attachment, and adds the text to the message's attachment text (at most 200,000 characters), which the trigger puts in the search vectors. An attachment is written only while it still waits, so a message the text pass has read again keeps what that pass wrote. A message gone from the server, or in a folder that was reset, stays waiting and is not tried again in the run. A stopped run stores nothing for the attachment it was on. | Races with the text pass and with expunges must lose nothing and loop on nothing. |
| OCR-5 | A picture smaller than 60,000 pixels, or with a side under 80, is marked "too small to hold text" without being read: it is a logo, an icon or a banner. The size is read from the picture itself (PNG, JPEG, GIF); a format whose size cannot be read cheaply is left to the OCR. | The first real archive had thousands of signature images, and each cost seconds of tesseract, three languages over. A scanned page is over two million pixels. |
| OCR-4 | Same limits as the other readers: 20 MB per attachment, the first 5 pages of a PDF at 150 dpi (`pdftoppm`), 60 s per tool, no shell, fixed arguments, a directory of its own, a cleared environment, one thread, capped output, and file names chosen from the type, never the sender's. English unless `FRK_OCR_LANG` says otherwise (`eng+nld+fra` reads all three; each language's data file has to be installed). `FRK_OCR=off` turns it off; `FRK_TESSERACT` and `FRK_PDFTOPPM` give the paths when they are not on the PATH. Without `tesseract` OCR is off and the attachments keep waiting. | The input is whatever a stranger attached. A mixed-language archive needs the languages named, which is why `FRK_OCR_LANG` exists. |
| SUGGEST-1 | The search box completes the term being typed: field names, then values. People and folders come from the index with their counts of shown messages (ignored mail is neither suggested nor counted); `is:`, `has:` and `in:` kinds are fixed; `lens:` offers the person's lenses. It only offers while the person is typing in the box, never inside a quoted phrase, and Enter takes a chosen suggestion before it searches. | 05 §7. The count says what a choice finds before it is made. |
| SCRUB-1 | Dragging across the timeline follows the pointer and opens the month under it on release; a press that moves under four pixels is a click. The drag only lands on months that have mail. | The "drag/keyboard date jump" of the plan. The keyboard path was built with the timeline. |
| SCALE-3 | With attachments read (DOCX, XLSX, PDF text), the 100,000-message first sync took 3 min 13 s (517 messages/s), against 64 s without. The bars held: timeline jump p95 113 ms, keyword with two facets p95 43 ms, a rule and a lens p95 20 ms. A keyword phrase search was p95 289 ms. | Reading attachments is about two thirds of a first sync's time; it is done once. |
| HL-1 | Hits carry `subject_parts` and `snippet_parts`: the subject, and a few words of the text round the matches, cut into parts that say which are the words searched for. The list marks them (`<mark>`). They are worked out for the page of hits only, in a second statement with `ts_headline`, so the search itself does not pay for them. The text looked through is the body and the attachments' text, the first 60,000 characters. | 05 §7: the list says why a message matched. The server sends parts and never markup, so nothing from a message can reach the page as anything but text; Postgres marks words with control characters that are removed from the source first. |
| HL-2 | A hit with no marked word in its text (matched by its people, by a prefix term such as `invo*`, by an accent the `english` vector does not fold, or beyond the 60,000 characters) keeps its stored snippet and has no parts. | Marking nothing is honest; the stored snippet is still the start of the message. |
| GRP-1 | `GET /search?group=thread` or `group=sender` returns one row for each conversation or sender address: its best match, with `group_count`, the number of its messages that match. A message with no thread, or no sender address, is a group of its own. The results screen has a Messages / Conversations / Senders switch, kept in the address as `g`. | 05 §7, result grouping. A conversation is one row, and the count says how much is behind it. |
| GRP-2 | Grouping ranks every matching message before it picks one for each group, so it costs more than the plain search (measured in SCALE-4). The reader's "Show the conversation" goes back to one row for each message, since one row for the conversation would hide the messages it asks for. The count is text, not a button: a button inside a list option is not reachable by assistive technology. | Honest cost, and no control nested in an option. |
| CHIP-1 | `GET /search/parse` cuts a query into its top-level clauses with the real parser: a word, a phrase, a field term (negated or not), an OR or a group. Each clause says where it is (in UTF-16 units, what a text input's selection counts), and comes with the query without it and, for a word, a phrase or a field term, the query negated or with its minus taken off. The browser only ever puts one of those texts in the box; it never edits the query itself. | 05 §7, query chips. The parser knows the spans; a browser counting characters its own way would cut an accent in two. |
| CHIP-2 | The results screen shows the clauses of the query that was run as chips: click one to select it in the box, the minus button leaves it out or includes it again, the cross removes it. Every action is a button with a name, reachable by keyboard. Dragging a chip into a lens is not built: "Save as a lens" saves the whole query. | The chips are a view of the text, which stays the one thing that is edited. |
| SCALE-4 | At 100,000 messages with attachments read, highlights cost nothing measurable (keyword p95 52 ms, phrase 266 ms). Results grouped by conversation: a keyword takes p95 66 ms, by sender 41 ms. The widest case, every message grouped by conversation, takes p95 401 ms, over the 300 ms target for a query: the winners are chosen among all matching messages before the folder lookup, which took it from 696 ms, but ranking 100,000 rows into groups is the cost that is left. | The bar of 300 ms is set for a keyword with two facets, which is 52 ms. The one query that is over is "show me everything as conversations", and it is a result the person asked for as a whole. Measured, not hidden. |
| EVAL-1 | The search quality gate (05 §8) is `frk eval search -user <email>`: it reads `testdata/eval/search/questions.yaml`, runs each question's query through the same search the app uses, and reports recall@10, the times, and the share of questions that needed an operator. A question passes when any one of its expected messages (named by stable key, such as `mid:<Message-ID>`) is in the top 10 and the answer came within 3 s. The gate passes at 90% over at least 30 questions; with fewer it says it cannot pass. It exits with an error when the gate is not passed, so it can stand in front of a merge. `frk eval list` shows a search's first results with their stable keys, to write the expected messages. | Measured the way 05 §8 says, on the person's own archive, with nothing sent anywhere. |
| EVAL-2 | `questions.yaml` and `results.txt` are ignored by git. The repository carries `example.yaml` and a README. | The questions are quotations of a private archive. |
| DEPLOY-1 | Two images and two Deployments. The web pods run the distroless image (role `api`); the worker pod runs `franking-worker`, the same binary on Debian with poppler and tesseract (eng, nld, fra, deu), as roles `worker,scheduler`. Both run as 65532 with a read-only root, no capabilities, and the worker has a scratch `/tmp`. | Attachment text and OCR need programs that a distroless image cannot hold, and those programs read whatever a stranger attached, so only the pod that has to carries them, and it can reach the mail server and the database and nothing else. |
| DEPLOY-2 | Franking has a PostgreSQL cluster of its own (CloudNativePG, pgvector image, `CREATEDB` and `CREATEROLE` for the application role, the extensions made by the superuser in the application database and in `template1`). | Each person gets a database and a role (ISO-1), and the extensions are not all trusted ones; a shared cluster that grants no application those rights is not enough. |
| DEPLOY-3 | Sign-in works with a public OIDC client: `FRK_OIDC_CLIENT_SECRET` is optional, and PKCE (already in use) is the proof. | A public client with PKCE keeps no secret to store, rotate or leak, and most identity providers can make one. |
| DEPLOY-4 | The master key is made once in the cluster by the secret generator (64 hex characters are the 32 bytes) and never pruned. It is not backed up: losing it costs the person's own data in Franking and a new connection of the mailbox, not the mail, and `frk keys reset` is the way back (KEYS-RESET-1). | Less secret management for an archive whose index is rebuilt from the server. |
| DEPLOY-5 | The search quality gate runs in the worker pod (`kubectl exec … /frk eval search`), with the questions copied to its scratch directory. | The archive's database is in the cluster, and the master key stays there. |

| KEYS-RESET-1 | `frk keys reset -user U [-yes] [-force]` is the way back when the master key is lost: it drops the person's own database and role, deletes their sessions and stored secrets, and writes an audit row; the next sign-in makes a new data key. It refuses while the current key still opens the person's data key, says what it would do without `-yes`, and is safe to run again. | Losing the key stops sign-in at "unwrap data key", so "just reset it" needs a command, not hand-written SQL. The price is the person's own data in Franking, not the mail, which the server holds. |
| DEPLOY-6 | The account that makes the people's databases may be a plain `CREATEDB CREATEROLE` account, as on a managed PostgreSQL: it grants itself `SET` and `INHERIT` on each role it makes, never re-states privileges in `ALTER ROLE`, checks the role has none it must not have, and copies new databases from `FRK_USERDB_TEMPLATE`, where the superuser has already made the extensions. | The first deployment failed on exactly these three PostgreSQL 16 rules, which a development superuser hides. A test now runs the whole life of a person's database as such an account. |
| LANG-1 | Search stems in three languages. Each message has an English, a Dutch and a French vector (subject A, people B, text C, attachments D), beside the exact one (no stemming, accents folded); a word matches in any of them and ranks by the best. A slash between two letters or digits is read as a space when indexing and when searching (`Vreemde/Verveelende`; `</tag>` and `http://` are left alone). Highlights are marked in the stemmer that matched. This reverses the English-only decision (G-15, SKIP-3): the first real archive is mostly Dutch, and its first gate run missed on Dutch and French word forms and on slash-joined words. | A word form the stemmer does not join stays a miss: Dutch Snowball reads "plaatsen" as `plaats` but "plaats" as `plat`. A hunspell dictionary would do better and is not in the database image. |
| SCALE-5 | With the three stemmers, at 100,000 messages: first sync 3 min 50 s (435 messages/s, 20% slower), keyword with two facets p95 59 ms, a two-word phrase p95 570 ms (it was 266 ms), grouped by conversation 122 ms, the widest case (everything by conversation) 483 ms, timeline 122 ms. | The cost of indexing and ranking three times is real but inside every bar. |
| LANG-2 | A plain word of five letters or more (letters only: not a number or a reference) also matches the longer words that begin with it, through the exact vector. Rank still comes from the stemmers, so these matches follow the others. | Joins forms no stemmer joins: Dutch Snowball reads "plaats" as `plat` and "plaatsen" as `plaats`. Five letters keeps "sign" from matching "signature" and "signal"; `word*` still says it explicitly. |
| GATE-1 | The search quality gate was passed on 2026-12-09 on the first real archive (about 7,000 messages, Dutch, French and English): 50 of 55 questions (91%) with the wanted message in the top 10, slowest answer 1.35 s, on Franking 0.2.5. The 55 questions are the ones drafted from the person's own mail and kept by them (docs/spec/05 §8), 13 of which were given a second word by a fixed rule after the first runs showed them to be one-word searches. The result is in the private `testdata/eval/search/` of the machine that ran it. | The bar (90% in the top 10 within 3 s) is met; the questions were written by the assistant from real mail and approved by the person, which the person chose to count in full. |
| SCALE-6 | With prefix matching, at 100,000 messages: first sync 3 min 42 s (450 messages/s), keyword with two facets p95 77 ms, a two-word phrase p95 655 ms, grouped by conversation 132 ms, everything by conversation 432 ms, timeline 125 ms. | Inside every bar. |
| RANK-1 | Ranking keeps `ts_rank_cd` without length normalization (flag 0). Measured on the real archive with the 55-question gate (`frk eval search -rank-norm N`): 0 and 32 gave 47 of 55, 1 and 33 gave 46, 8 gave 44, 2 gave 43, 4 gave 33. Dividing by length favours short mails over long documents, and the questions are about both. | An experiment with a clear answer, kept so that nobody repeats it. |
| OCR-6 | The OCR job reads two messages at once (`FRK_OCR_PARALLEL`, default 2), each with one tesseract on one thread, and says how far it has got every 50 attachments. | The first real archive had a few hundred scans; one at a time took hours. |

## P3: tags and bulk actions

| Ref | Decision | Why |
|---|---|---|
| TAG-1 | Tags are the person's own and live in their database; nothing is ever written to IMAP. A name is 1 to 64 characters without control characters, unique without regard to case, and a slash nests it for display. `tag:name` finds a tag and `tag:Clients/*` a whole branch. Each assignment keeps the message's `stable_key`, so it can be linked again after a rebuild of the index. Search hits carry their tags. | G-03, docs/spec/06 §1. |
| TAG-2 | A bulk action is a batch with three steps: **stage** (`POST /bulk`: a selection and an action are counted and recorded, nothing changes), **apply** (`POST /bulk/{id}/apply`: the selection is evaluated again, so a query that matches more now reports its `drift`; one transaction, all or nothing) and **undo** (`POST /bulk/{id}/undo`, for 24 hours). The only actions are `tag.add` and `tag.remove`: there is no action that touches mail. | docs/spec/13, 12 §7. A query is a selection that stays true to what the person saw, and drift says when it did not. |
| TAG-3 | A selection is a query (re-evaluated at apply, less `exclude_ids`) or a list of up to 10,000 ids, never both and never empty. A query selects what the search lists: the same visibility, so ignored mail is not tagged, and only messages that still have a copy in an indexed folder. | A bulk action must not reach what the search hides. |
| TAG-4 | Undo is exact. The rows an apply changed are kept; undoing an add takes the tag off only the messages that got it from this batch, and undoing a removal gives it back with the source and the time it had. A test compares the whole table before and after. | G-03a, "undo restores the exact previous state". |
| TAG-5 | The interface: "Tag these…" on the results of a search opens a dialog that previews how many messages would change (and how many already have the tag), five samples and where they are; a selection of more than 1,000 names its count on the button. Applying shows a notice with Undo. `l` tags the open message; the sidebar lists the tags with their counts. | docs/spec/12 §7. |
| TAG-6 | Measured at 100,000 messages: 22,259 messages tagged in 0.6 s (the bar is 20,000 in 10 s), and undone in 14 ms with the table exactly as it was. | docs/spec/20, P3 acceptance. |


## What P2 leaves out on purpose

These are in the P2 list of docs/spec/20-phases.md. They are not built, each for a reason that can be checked, and each says what would change the answer.

| Ref | Left out | Why | Build it when |
|---|---|---|---|
| SKIP-1 | SSE events (`mail.*`, `sync.progress`) and counts that update as mail arrives | The mailbox is an archive that changes when the person syncs it, not a stream. The lens counts and the "index still being built" notice are read again every minute, and the watch already brings new INBOX mail into the index in about 650 ms. Pushing to browsers from the worker needs a channel between the processes (LISTEN/NOTIFY on the control database) and a reconnecting stream in the SPA. | Someone keeps a live inbox in the app, or P3's bulk actions need progress to show. |
| SKIP-2 | `daily_rollups`, kept up to date as mail arrives | The timeline and the facets are counted from the index at read time: 108 ms for the timeline and 45 ms for the facets at 100,000 messages (SCALE-3, SCALE-4), under their bars of 200 and 300 ms. | The timeline p95 passes 150 ms at a size the person has. |
| SKIP-3 | Language detection, quotation and signature removal beyond quoted lines | Every message is stemmed in English, Dutch and French (LANG-1), so nothing needs to know its language. Signatures and quotations decide nothing the search uses yet. | The quality gate shows signatures or quotations costing recall. |
| SKIP-4 | The lens diff ("12 new since Tuesday, 3 left the lens") | It needs the list of who was in the lens at the last view. "New since last view" is built. | The person asks what left a lens. |
| SKIP-5 | Trigram matching of addresses and subjects (typos) | A second matching path that ranks against the first, and the search quality gate is the way to learn whether people's questions need it. | The quality gate misses questions for spelling. |
| SKIP-6 | The IMAP SEARCH fallback for folders left out of the index | A folder left out is browsable live; searching it would mean a second, slower answer with no ranking and no facets. | Someone leaves a large folder out and wants to search it. |
| SKIP-7 | The thread view with read messages collapsed | "Show the conversation" lists a conversation's messages in the results, and grouping shows it as one row. The collapsed reading view belongs with the reader's redesign. | The reader gets its next pass. |

