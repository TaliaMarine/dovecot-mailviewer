# The MCP endpoint and access tokens

Franking can be read and organised by AI agents that speak MCP (Claude Desktop, Claude Code and others). It is **off unless you turn it on**,
and it is meant for the internal network or a VPN (G-34), not the public address.

## Turning it on

| Setting | What it does |
|---|---|
| `FRK_MCP_ENABLED=true` | The endpoint, the access-token API and *Settings → Connections* exist. Without it none of them do. |
| `FRK_MCP_ADDR=:8090` | Serve `/mcp` on a listener of its own, and **not** on the web address. Empty serves `/mcp` on the web address (fine for a laptop, not for a public host). |
| `FRK_MCP_URL` | What the token form tells clients to connect to. Empty: the web address plus `/mcp`. |
| `FRK_MCP_TOKEN_MAX_DAYS` | The longest a token may live (default 365). |
| `FRK_MCP_TOKEN_NO_EXPIRY=true` | Lets a token be made with no end. Off by default. |

In the Helm chart: `mcp.enabled`, `mcp.url`, `mcp.tokenMaxDays`, `mcp.allowNoExpiry`. The chart gives the web pod a second port (`mcp.port`, 8090)
and a **ClusterIP Service of its own** (`<release>-mcp`); the route does not point at it, so the public address never serves `/mcp`. Reach it from
inside the cluster, or publish that Service on an internal-only gateway. With Cilium policies on, `networkPolicy.mcpIngressNamespace` names who may reach
the port.

## Tokens

A person makes a token in *Settings → Connections*: a name, an expiry, **scopes**, and optional **restrictions**. The secret (`frk_pat_…`) is shown
once and only its hash is kept. It is checked on every request: revoking, expiry, a disabled person and the administrator's switch take effect at the next call.

| Scope | Lets the token |
|---|---|
| `mail:search` | search; list lenses, tags and cases; facet counts |
| `mail:read` | read messages and conversations as text |
| `mail:attachments` | list attachments (one row per distinct file, and `attachment:word` to find the ones with a word inside), fetch one (up to 1 MB), read the text of one |
| `mail:export` | create exports of what it can see (at most 10,000 messages) |
| `organize:write` | add and remove tags, put messages in cases, undo its own batches. Never pre-ticked. Nothing here touches the mail server. |

**Restrictions** narrow what a token sees: only some lenses, folders or cases, nothing in some bundles, nothing older than a date. They are written as a search
that the planner adds to *every* query the token makes (searches, counts, ids it names, exports), at the same place that hides ignored mail. The Ignored view
is closed to every token. If a restriction cannot be worked out (its lens was deleted), the token sees nothing and says why; it never falls back to seeing everything.

## What an agent gets

Tools: `search_messages`, `facet_counts`, `list_lenses`, `run_lens`, `list_tags`, `list_cases`, `get_message`, `get_thread`, `search_attachments`, `get_attachment`,
`get_attachment_text` (the text the worker read when it indexed the message: PDFs through `pdftotext`, Word, Excel, text, and OCR of scans; read back 64 KB at a time with `offset`, so the web pod needs no PDF reader), `create_tag`, `tag_messages`, `add_to_case`, `undo_batch`,
`export`, `get_export`. Every result that holds email text carries a notice that it is untrusted data, and bodies sit between
`<<<UNTRUSTED EMAIL TEXT` and `UNTRUSTED EMAIL TEXT>>>` markers. Limits: 64 KB of body per message, 100 results a page, 60 calls a minute per token (429 with `Retry-After`),
5,000 messages changed in one tagging call.

Changes are applied at once, keep the token's name and its reason (`rationale`) with every tag, and come back as a batch id; `undo_batch` takes a whole batch back, for 24 hours,
and only for the token that made it. The person sees who tagged what in the tag's search results and in the activity of the token.

## Watching it

- *Settings → Connections → Activity* lists a token's last 500 calls (tool, arguments shortened, result count, time, failures).
- The audit log has `mcp.call` (actor kind `token`) for every call and `mcp.auth` for refused secrets; `token.create`, `token.rotate`, `token.revoke` for the person's own actions.
- To stop everything at once: `FRK_MCP_ENABLED=false`, or "Revoke all" in the form.

## Connecting a client

    claude mcp add --transport http franking https://<internal address>/mcp --header "Authorization: Bearer frk_pat_…"

or, for clients that take a JSON file, `{"mcpServers": {"franking": {"type": "http", "url": "https://…/mcp", "headers": {"Authorization": "Bearer frk_pat_…"}}}}`.
The server is stateless and speaks MCP 2026-07-28 (older clients are negotiated by the SDK).
