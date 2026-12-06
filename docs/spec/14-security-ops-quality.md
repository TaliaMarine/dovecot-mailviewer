# 14 — Security, operations, testing and quality

## 1. Threat model (STRIDE summary)

| Threat | Vector | Control |
|---|---|---|
| Cross-user data access | IDOR, query bugs, MCP restriction bypass | user_id-scoped repositories + Postgres RLS + opaque IDs + planner AND-injection of restrictions + integration tests that try to cross users on every endpoint |
| Malicious email HTML/JS | XSS, CSS exfiltration, tracking | server sanitize + client DOMPurify + sandboxed iframe (no scripts) + srcdoc CSP + image proxy + link interception |
| SSRF | image proxy, remote content fetch | resolve-then-check against private/link-local/loopback/metadata ranges, no redirects to blocked ranges, size/time caps |
| Prompt injection | email content steering AI | data-delimited prompts, schema-only outputs, no side-effect tools in pipelines, injection badge, MCP output wrapping (07 §9) |
| Credential theft | DB dump, logs | AES-256-GCM envelope encryption of the stored IMAP password, master key outside the DB, secret redaction in logs (slog `ReplaceAttr`), token hashes only |
| Stored IMAP passwords | DB dump, or a compromise of the running app | per-user AES-256-GCM envelope encryption, master key mounted as a Kubernetes Secret (never in the DB), passwords never logged, retries stop after failures so the app cannot lock the mailbox out |
| OCR of hostile attachments | crafted scans or PDFs exploiting parsers | tesseract and the PDF text extractor run in a sandboxed sidecar: no network, read-only input, memory and time limits |
| Session hijack / CSRF | cookies | `__Host-` cookies, SameSite, CSRF token + Origin check, session rotation at login, back-channel logout |
| PDF renderer exploitation | crafted HTML | Chromium in a separate container, JS off, network intercepted (data: only), fresh context, resource limits, seccomp |
| Export path traversal | filenames | `os.Root`-scoped export dir, generated filenames |
| Admin abuse | reading mail | no content access path for admins, and no break-glass feature (G-09) |
| DoS by heavy queries | facets/AI on huge scopes | timeouts, per-user concurrency limits, AI quotas, rate limits (token bucket per user/token/IP) |

Security headers on the SPA: a strict CSP (`script-src 'self'`, no inline), `frame-ancestors 'none'`, HSTS, `Referrer-Policy: no-referrer`, `Permissions-Policy` minimal, and COOP/CORP.

## 2. Configuration

A single YAML file plus `FRK_*` env overrides plus `--flags`. Validated at boot, and startup fails loudly with an exact pointer (`auth.roles.claim: unknown claim "uid"`). `frk config print --redacted` prints the effective config. Secrets can be `file:` references for container secret mounts.

## 3. Observability

- **Logs:** JSON slog with `request_id`, `user_id` (internal id, not email), and `job_id`. Content is never logged. Subject lines are logged only at debug level, and only when `log.allow_subjects: true`.
- **Metrics:** HTTP RED, IMAP connections and commands by purpose, sync lag per user (p95), index coverage, AI queue depth/latency/tokens, job outcomes, export volume, PG pool stats.
- **Traces:** OpenTelemetry, with spans around IMAP commands, SQL (pgx tracer), LLM calls (model, tokens, never prompts) and PDF renders. OTLP export is optional.

## 4. Backups and data lifecycle

- **Per-user databases (ISO-1):** backups and restores can be done per database, and a user purge drops one database. The restore drill (P9) restores one user and the whole cluster.
- **Restore drill, dev version (built, P0):** `task drill:restore` dumps the dev database, restores it into a fresh one, compares the data, opens every stored secret with the master key (`frk keys verify`), starts the app on the restored copy, shows that a different master key is refused, and rotates the key on the restored copy. The backup is only complete together with the master key (docs/ops/keys.md). The production drill (P9) does the same with a CloudNativePG backup.
- Only the **user-owned** tables need backups for correctness (03 §table). Backups are scheduled by the CloudNativePG operator to object storage (G-16), with a restore drill in P9. A separate logical dump of only the user-owned tables gives a smaller, faster backup for the parts that cannot be rebuilt.
- `frk user purge <id>` deletes everything about a user (GDPR erasure) and leaves an audit tombstone.
- Retention defaults: exports 72 h, sessions 30 d after expiry, audit 400 d, AI ledger 90 d.
- Encryption at rest: encrypted volumes and backups for the database (G-12). Application-level encryption only for the stored IMAP password and secrets (02 §4). Bodies and vectors are not encrypted at the app layer, so search keeps working.

## 5. Testing strategy

| Level | What | Tooling |
|---|---|---|
| Unit | query parser (fuzzing + round-trip property tests), planner SQL snapshots, MIME parsing, threading, sanitizer, quote stripping, entity extractors, taxonomy tree ops | `go test`, `testing/quick`, native fuzzing, golden files |
| Contract | IMAP client vs **real Dovecot 2.4** (CONDSTORE, NOTIFY, EXAMINE-only sessions (no writes), UIDVALIDITY reset, expunge during fetch) | testcontainers-go |
| Integration | API end to end with PG + Dovecot + fake LLM (deterministic stub server implementing the llama.cpp API surface) | testcontainers-go, `httptest.NewTestServer` + `synctest` for timing-sensitive sync |
| Isolation | for each endpoint and MCP tool: user A tries B's IDs, queries, cursors and export links → must 404 | table-driven, generated from the OpenAPI route list |
| Frontend unit | components, query chips, drill contract, token contrast | Vitest + Vue Test Utils |
| E2E | key journeys per phase (login → search → open → tag → lens → export; AI report wizard; token create → MCP call) | Playwright + axe-core |
| Performance | synthetic 5M-message mailbox, 5 users; search, facets, scrubber, list scroll, sync throughput | k6 + `frk seed --scale` |
| AI quality | eval harness (07 §10) with thresholds per pipeline | `frk eval` |
| Security | `govulncheck`, `gosec`, `npm audit`, ZAP baseline against dev stack, sandbox-attribute test, SSRF test matrix | Taskfile targets |

**MIME torture corpus** (`/testdata/corpus`): broken charsets, nested multipart/alternative/related, TNEF, calendar, S/MIME, 8-bit headers, RFC 2231 filenames, giant attachments, zero-byte bodies, missing Message-ID, duplicate Message-ID, Outlook HTML, Apple Mail, mailing-list footers, and multilingual (NL/FR/DE/EN/ES/AR/ZH/JA).

## 6. Definition of done (every phase)

1. Acceptance criteria of the phase are met and demoed on the dev compose stack with seeded data.
2. Unit + integration + isolation tests are green, with coverage ≥ 75% on `internal/search`, `internal/auth` and `internal/imap/sync`.
3. The UX quality gates (12 §10) pass for new screens.
4. OpenAPI regenerated, TS client regenerated, no type errors (`vue-tsc`, TypeScript 6.x).
5. Docs updated: this spec, operator docs (config keys) and a user-facing feature note.
6. No new `govulncheck`/`npm audit` high findings.
