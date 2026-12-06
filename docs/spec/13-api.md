# 13 — HTTP API (summary; `api/openapi.yaml` is authoritative once generated)

Base path `/api/v1`. JSON bodies. Errors are `application/problem+json`. Cookie session plus CSRF header for the SPA. `Authorization: Bearer frk_pat_…` is accepted on `/api/v1` too, but only for endpoints tagged `token-ok` (same scopes as MCP). Pagination is keyset (`cursor`, `limit ≤ 200`).

| Area | Endpoints |
|---|---|
| Auth (browser redirect flows are plain handlers and are not in the OpenAPI document; `/api/v1/me` is) | `GET /auth/login`, `GET /auth/callback`, `POST /auth/logout`, `POST /auth/backchannel-logout`, `GET /api/v1/me` (user, role, features, quotas, index coverage), `POST /api/v1/connection` (verify and store Dovecot login and password), `GET /api/v1/connection` (status), `DELETE /api/v1/connection` (forget the stored password) |
| Mailboxes | `GET /mailboxes` (tree + counts + sync state), `PATCH /mailboxes/{id}` (exclude from index/AI). **As built (P1):** `GET /api/v1/mailboxes` lists the folders with the server's own counts, and `GET /api/v1/messages?mailbox=NAME&cursor=&limit=` pages a folder newest first, read live over IMAP. Search arrives with the index (P2). |
| Search | `POST /search` `{query|question, group, sort, cursor, limit, facets[], explain}` → `{items, next_cursor, facets, interpreted, partial, incomplete, timing}` ; `POST /search/histogram` `{query, grain}` → buckets (scrubber) ; `POST /search/suggest` `{prefix, context}` ; `POST /search/parse` (validate + AST + errors with positions) |
| Messages (**as built:** ids are opaque `msg_…` values naming mailbox, UIDVALIDITY and UID; a renumbered folder answers `409 mailbox-changed`; attachments are addressed by index; downloads are always `attachment`, `nosniff`, `CSP: sandbox`, and HTML or SVG is served as an opaque download) | `GET /messages/{id}` (envelope, sanitized html, text, attachments, entities, tags, classifications, locations) ; `GET /messages/{id}/raw` ; `GET /messages/{id}/attachments/{part}` ; `GET /threads/{id}` ; `GET /threads/{id}/briefing` (SSE stream if generating) |
| Organize | `GET/POST/PATCH/DELETE /tags` ; `POST /bulk` `{selection: {query}|{ids}, actions[]}` → staged batch `{id, preview, counts}` ; `POST /bulk/{id}/apply` ; `POST /bulk/{id}/undo` ; `GET/POST/PATCH/DELETE /lenses` ; `GET/POST/... /cases`, `/cases/{id}/items` ; `PUT /messages/{id}/note` ; `GET/POST/... /rules`, `POST /rules/{id}/backfill-preview` |
| People | `GET /correspondents?query=` ; `GET /correspondents/{id}` ; `GET /graph?query=` |
| Taxonomy | `GET/POST/PATCH /taxonomies`, `/taxonomies/{id}/categories` (tree ops: move, merge, split) ; `POST /taxonomies/discover` `{scope, intent, depth}` → job ; `GET /review-queue?taxonomy=&min=&max=` ; `POST /classifications/decide` `{selection, category, decision}` |
| AI | `POST /ai/synthesize` `{query, kind, question}` → SSE ; `GET /ai/ledger` ; `GET /ai/status` |
| Reports | `GET/POST/PATCH/DELETE /reports` ; `POST /reports/{id}/run` ; `POST /reports/query` `{definition, drill_path}` (ad-hoc, powers the editor) ; `GET /reports/{id}/runs/{run}` ; `POST /reports/{id}/drill` `{mark}` → predicate + search result |
| Export | `POST /exports` `{selection, format, options}` → job or stream ; `GET /exports` ; `GET /exports/{id}/download` (signed) |
| Tokens | `GET/POST /tokens` ; `PATCH /tokens/{id}` (restrict) ; `POST /tokens/{id}/rotate` ; `DELETE /tokens/{id}` ; `GET /tokens/{id}/activity` |
| Events | `GET /events` (SSE: `mail.added`, `mail.updated`, `mail.removed`, `lens.counts`, `job.progress`, `job.done`, `classification.changed`, `sync.progress`, `ai.status`) |
| Settings | `GET/PATCH /settings` (layout, density, shortcuts, language, AI toggles, image loading per sender) |
| Admin | `/admin/users…`, `/admin/dovecot…`, `/admin/ai…`, `/admin/jobs…`, `/admin/audit`, `/admin/policies`, `/admin/diagnostics` (role `admin` + CSRF, every call audited) |
| Infra | `/healthz`, `/readyz`, `/metrics`, `/.well-known/oauth-protected-resource/mcp`, `/mcp` |

**Selection object** (used by bulk, export, cases, reports and MCP): `{ "query": "…", "exclude_ids": [...] }` or `{ "ids": [...] }` (max 10k ids). A query-based selection is re-evaluated at apply time, and the preview's `as_of` lets the server report drift ("312 new messages matched since preview. Apply to 18,516?").
