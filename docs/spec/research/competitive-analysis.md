# Research: reference applications (read 2026-11-28)

Sources: the GitHub repositories (source trees read directly) and doc.dovecot.org 2.3/2.4.2.

| | SnappyMail | Dovecot-Admin | oxi | Rav (oxi fork) |
|---|---|---|---|---|
| Stack | PHP 8.2 (MailSo), Knockout, no DB | C++ Qt desktop (2008–2011, abandoned) | Rust Axum + async-imap + SQLite + Tantivy; Next.js 16 | same as oxi |
| IMAP auth | SASL list incl. XOAUTH2/OAUTHBEARER; plugins: Nextcloud OIDC token pass-through, `proxy-auth` (Remote-User + master user) | n/a (edits passwd-file, shells out to `dovecotpw`) | plain LOGIN, password kept in memory | same + TOTP/passkeys for the app |
| Search | IMAP SEARCH only (FUZZY if available); Gmail-like operators | — | per-user Tantivy + SQLite headers; Gmail-like operators | same |
| Sync/cache | folder etag = md5(MESSAGES,UIDNEXT,UIDVALIDITY,UNSEEN,HIGHESTMODSEQ); cached SORT/THREAD | — | IDLE per folder, 3-min reconcile, CONDSTORE CHANGEDSINCE, deletions by count | same; capped concurrent connects after an OOM incident |
| UX | 3 layouts, rich shortcut set, `?` help | — | cmdk palette, J/K, bulk bar, WebSocket | + Sieve, undo-send, PGP |
| Export | attachments zip, raw .eml | — | contacts only | — |
| AI / MCP / analytics | none | none | none | none |

## What we borrow
- **Two ways into Dovecot:** OIDC token pass-through over OAUTHBEARER, as in SnappyMail's Nextcloud plugin, and a master user for background work, guarded by `result_success=continue` and a global read-only ACL. → 02 §4.
- **STATUS etag** for cheap cache invalidation of the list, sort and thread caches. → 04.
- **Pool rules (oxi):** throw away a connection on any error, NOOP before reuse, never send `CLOSE` (it expunges), cap connections per user. **Connect storm cap (Rav)**. → 04 §2.
- **Gmail-style operators** shared by client and server. → 05 §1.
- Rav's hardening: opaque folder IDs, an HMAC-signed link/image proxy, trusted-proxy CIDRs, a custom CA path. → 01 §5, 04 §6, 14.
- SnappyMail's shortcut vocabulary (R/A/F, Z archive, `/` search, `?` help) as a familiar baseline. → 12 §6.

## What we avoid
- Plaintext IMAP passwords held in process memory (oxi/Rav).
- Trusting a `Remote-User` header without a trusted-proxy check (SnappyMail proxy-auth).
- Finding Trash/Junk by folder name instead of SPECIAL-USE. Detecting expunges by count.
- Content-Type heuristics standing in for real attachment detection.
- Shell-outs and passwd-file edits for administration. Batching several doveadm HTTP commands in one request (Dovecot's docs warn against it).
- One SQLite database per user, which blocks cross-user operations and analytics.

## Open ground (our differentiators)
Local AI (semantic search, triage, briefings, synthesis, taxonomy discovery), drill-down analytics, an MCP endpoint with token governance, PDF/MBOX/Maildir export and cases, and OIDC group → role mapping.

## UX method references
- **impeccable** (pbakaus): Operate-mode rules for app UI (scanability over expression), a deterministic slop detector (`npx impeccable detect`), and the `audit`/`critique`/`harden`/`polish` passes. → 12 §10 and the phase exit criteria.
- **ui-ux-pro-max** (nextlevelbuilder): product rows say an email client is "flat + Swiss, 150 ms transitions, no shadows", a productivity tool needs keyboard shortcuts, and an analytics dashboard is "data-dense + drill-down, export, virtualize". It has a chart-type selection DB and density dials. → 12 §2, 08 §5.
