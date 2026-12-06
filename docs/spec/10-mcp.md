# 10 — MCP endpoint and token management

## 1. Endpoint

- `POST /mcp`: **Streamable HTTP** transport, MCP spec **2026-07-28** (stateless: no `initialize` handshake, protocol version and capabilities sent per request in `_meta`, `server/discover` implemented, required `Mcp-Method`/`Mcp-Name` headers checked).
- Implementation: `modelcontextprotocol/go-sdk` v1.8 `NewStreamableHTTPHandler(..., Stateless: true)` behind our auth middleware. Clients still on older spec revisions are handled by the SDK's version negotiation where it supports them; which ones we support is listed in admin docs (G-34).
- Enabled per deployment (`features.mcp`), and per user (a user can opt out entirely).

## 2. Authentication

Two accepted bearer types, both resolving to `(user, scopes, restrictions)`:

1. **Personal access tokens (PATs)**, phase 4. These are created in the app UI.
2. **OAuth 2.1 access tokens** from Authentik, phase 8 (G-34). The app acts as an OAuth **resource server**, serves RFC 9728 Protected Resource Metadata at `/.well-known/oauth-protected-resource/mcp`, returns `WWW-Authenticate: Bearer resource_metadata="…"` on 401, validates `aud` = our resource URI (RFC 8707), and maps IdP scopes to ours. This lets MCP clients that implement the spec's auth flow connect without copy-pasting tokens.

Unauthenticated requests get a 401 with the PRM pointer. Invalid or insufficient scope gets a 403 with `error="insufficient_scope" scope="…"`.

## 3. Token management UI (Settings → Connections)

- **Create token:** name, expiry (7/30/90 days, custom ≤ admin max, "no expiry" only if admin allows), scopes (checkboxes with plain-language descriptions), optional **restrictions** (only these lenses / mailboxes / cases, exclude bundles like Security, date floor such as "nothing older than 2024").
- The secret is shown **once**, with copy buttons and ready-made config snippets for common MCP clients (JSON config block, CLI one-liner).
- **List:** name, prefix `frk_pat_ab12…`, scopes, restrictions, created, last used (time, IP, client name from the MCP `_meta` client info), expiry countdown. Actions: revoke, rotate (new secret, same settings), and edit restrictions (scopes can only shrink).
- **Activity:** per-token log of the last 500 tool calls (tool, arguments summary, result count, latency). This is the user's own audit view.
- Admin can set the max lifetime, disable PATs, see token counts per user (never secrets), and revoke all of a user's tokens.

## 4. Scopes

| Scope | Grants |
|---|---|
| `mail:search` | search, list lenses/tags/categories, metadata of results |
| `mail:read` | read full message bodies and threads (sanitized text/markdown) |
| `mail:attachments` | list and download attachments |
| `mail:export` | create exports (EML/MBOX/PDF) |
| `ai:use` | invoke briefings and synthesis (uses the user's AI quota) |
| `reports:read` | list and run reports, read results |
| `organize:write` | add/remove tags, add to cases, accept/reject classifications. Opt-in, never pre-ticked (G-35). |

## 5. Tools (initial set)

| Tool | Input (JSON schema) | Output |
|---|---|---|
| `search_messages` | `query` (our language) or `question` (NL), `limit≤100`, `cursor`, `group` | items: id, date, from, subject, snippet, mailbox, tags, categories; `next_cursor`; `interpreted_query` |
| `get_message` | `id`, `format: text|markdown|headers|raw` | message with headers, body (sanitized), attachment list |
| `get_thread` | `id`, `include_bodies` | ordered messages |
| `summarize_thread` | `id` | the briefing schema (07 §5) with citations |
| `synthesize` | `query`, `kind`, `question` | the synthesis schema with citations |
| `list_lenses` / `run_lens` | `id`, `limit` | as search |
| `list_categories` | `taxonomy?`, `path?`, `depth?` | tree with counts |
| `facet_counts` | `query`, `facets[]` | facet → value → count |
| `run_report` | `id` or inline definition, `drill_path?` | panels as data tables (not images) |
| `get_attachment` | `message_id`, `part` | MCP resource link (`resource://`) / blob with size cap |
| `tag_messages` | `ids[]`, `add[]`, `remove[]` | count changed (scope `organize:write`) |
| `add_to_case` | `case`, `ids[]`, `note?` | |
| `export` | `query|ids|case`, `format` | job id + download resource when done |

- **Resources:** `frk://message/{id}`, `frk://thread/{id}`, `frk://attachment/{id}/{part}`, `frk://report/{id}`.
- **Prompts:** "Weekly digest of my VIP mail", "Find unanswered questions directed at me", "Build an evidence list for…"
- **Guardrails:** restrictions are applied in the planner (AND-ed into every query). Output size caps apply (per message 64 KB text, per call 1 MB). Per-token rate limit defaults to 60 calls/min. Every body returned to an MCP client is wrapped with a note that the content is untrusted email data, to reduce injection into the calling agent.
- Every call is written to `audit_log` (actor_kind=`token`) and to the per-token activity log.
