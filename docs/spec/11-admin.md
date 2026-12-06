# 11 — Admin console and Dovecot integration

Admins operate the system. The app has no feature for reading another user's mail (G-09). Password control in dovecot-usermanager is a separate, accepted capability (ACC-1). Every admin page shows **metadata and health, never content**.

## 1. Pages

| Page | Contents | Actions |
|---|---|---|
| **Overview** | instance health (API, workers, PG, Dovecot, llama, Chromium), sync backlog, AI queue depth by priority, error rate, storage (PG size by table group) | — |
| **Users** | list with identity (iss/sub, email), role (from groups), Dovecot login, connection status, account status, last login, mailbox count/size (cached), index coverage %, AI coverage %, token count | disable user (app-side), force re-login, revoke tokens, resync, reindex text, re-embed, drop cache, export *metadata* stats |
| **User detail** | per-mailbox sync state (UIDVALIDITY, modseq, last sync, errors), IMAP connection log (purpose, duration), AI ledger (counts and tokens, no content), quota (doveadm) | per-mailbox resync, kick IMAP sessions (doveadm `kick`) |
| **Dovecot** | server capabilities (as probed), `doveadm who`, mailbox quotas overview, FTS status | `fts rescan`/`index` per user/mailbox, `force-resync`, `kick` |
| **AI** | model roles → endpoint/model mapping, live `/slots`, tokens/s, latency, queue, failures, eval results per model, prompt versions | assign models to roles, test prompt (on synthetic data only), pause/resume backfill, set quotas and windows, trigger re-run of a pipeline (marks stale) |
| **Taxonomies** | global taxonomy templates (shown to users as starters), system bundle definitions and translations | create/edit templates |
| **Policies** | export enabled/limits, PAT lifetime, MCP on/off, AI per-feature toggles, raw-cache policy, retention (exports, audit, sessions), redaction before AI | — |
| **Audit log** | filterable (actor, action, target, date), export CSV | — |
| **Jobs** | River dashboard (queues, running, failed with error, retry/cancel) | retry/cancel/discard |

## 2. doveadm HTTP API client (`internal/admin/doveadm`)

- Config: `dovecot.doveadm.url` (`https://dovecot:8080/doveadm/v1`), and API key via `X-Dovecot-API` (preferred) or Basic.
- **One command per request.** Dovecot's docs warn that batched payloads can misbehave, so the client serializes calls through a semaphore (default concurrency 4) with a timeout per command.
- **Allowlisted commands only** (typed Go methods, no generic passthrough):

| Method | doveadm | Used by |
|---|---|---|
| `Who()` | `who` | admin Dovecot page |
| `Kick(user)` | `kick` | user detail |
| `QuotaGet(user)` | `quota get` | admin and user (own quota in settings) |
| `MailboxStatus(user, mbox, fields)` | `mailbox status` | diagnostics, cross-check sync |
| `FTSRescan(user)` / `Index(user, mbox)` / `FTSOptimize(user)` | `fts rescan`, `index`, `fts optimize` | admin Dovecot page |
| `ForceResync(user, mbox)` | `force-resync` | admin, after corruption reports |
| `UserLookup(user)` | `user` | mapping validation ("does this Dovecot user exist?") when the user connects their mailbox |

- Account management (create, delete, password reset) is done by dovecot-usermanager, not here (G-10 and 02 §9). Franking only shows connection status.
- Not exposed: `expunge`, `purge`, `backup/sync`, `mailbox delete`, and anything that writes mail, changes an account, password or quota setting (G-10). Those are destructive operations outside this product's scope (G-10).
- Every doveadm call is audited with its parameters.

## 3. Health and diagnostics

- `/healthz` (liveness), `/readyz` (PG reachable, migrations applied), and `/metrics` (Prometheus, admin network only or token-protected).
- A **diagnostics bundle** button collects config (redacted), versions, capability probes, queue stats and the last 1,000 error logs, with no mail data, as a zip for support.
