# 00 — Vision, scope and principles

> Name: **Franking** (decided, G-01). Repository: `dovecot-mailviewer`. Scale and team: 5 users, one part-time engineer (G-05, G-44).

## 1. One-sentence product

A self-hosted, multi-user **mail archive explorer** for Dovecot. Each person signs in with OIDC and sees only their own Dovecot mailbox. They can find any message in seconds, sort it into as many virtual contexts as they want, ask questions in plain language, build drill-down reports, and export what they find to PDF or standard mail formats. All AI runs on a local llama.cpp service on the network.

## 2. Who it is for

| Persona | Situation | What "done" looks like |
|---|---|---|
| **The archivist**: knowledge worker, 50k–500k messages | Years of mail across nested folders, can't remember where anything is | Finds "the invoice from the contractor we used last spring" on the first try |
| **The investigator**: finance, legal, audit | Needs to collect evidence across threads, count things, prove things | A *case* bundle of 37 messages exported as one paginated PDF with an index |
| **The analyst**: manager, ops | Wants to understand the mail: who, what, how much, trends | A report "Vendor mail 2025 by project → issue type" with a drill-down to each list of messages |
| **The operator**: admin group in OIDC | Runs this app and its services | Sees sync, index and AI health, fixes a broken index, manages models. The app has no feature for reading anyone else's mail (G-09) |
| **The agent**: an MCP client (Claude, local agents) | Needs governed, scoped, revocable access to one user's mail | A personal token limited to `mail:read` on two lenses, expiring in 30 days |

Priority when features compete: archivist first, then analyst, then investigator (G-04). Licence: AGPL-3.0 (G-43).

## 3. Scope

### In scope (application)
- Mail sources: IMAP mailboxes only. Old archives are loaded into Dovecot by an operator outside the app, then read like any other mailbox (SRC-a). The app has no import feature.
- Sign-in through Authentik (OIDC). Group claims map to the `user` and `admin` roles. Each user connects their own Dovecot mailbox once, with their IMAP login and password (G-07).
- Reading mail: mailbox tree, threads, a safe HTML reader, attachments, raw source.
- Full-text, faceted, semantic and natural-language search, including the deepest levels of AI categories.
- Virtual views (lenses), multi-dimensional tags, manual collections (cases).
- AI on local llama.cpp: embeddings, triage bundles, entity extraction, thread briefings, cross-result synthesis, classification, taxonomy discovery.
- Analytics: static and AI-dimension reports, drill-down charts, report snapshots and export.
- Export: PDF (message, thread, selection, case), EML, MBOX (mboxrd), Maildir zip, CSV/JSON metadata.
- An MCP endpoint (Streamable HTTP) with in-app personal access token management.
- An admin console with a focused doveadm integration.
- A PostgreSQL cache/index (metadata, text, vectors, AI results).

### Out of scope for now
- Helm chart and GitHub Actions workflows (deferred to P10; the target is a Kubernetes cluster, G-45).
- Composing and sending mail (SMTP). It is a viewer (G-02).
- Any write to the mail server. IMAP is read-only forever: no flags, keywords, moves, archive or delete (G-03). Read state is app-only (G-03a).
- Built-in chat assistant. Later, P11 (G-27). MCP covers agents until then.
- Indexing shared or other users' folders. They are shown live, not indexed (G-11).
- Unsubscribe, delete or other cleanup suggestions. The app stays a viewer (P-3).
- Calendar/contacts (CalDAV/CardDAV).
- Non-Dovecot IMAP servers. The code should not *prevent* them, but nothing is tested against them.
- Cloud LLM providers. The provider interface allows them later; they are off by default and never silently enabled.

## 4. Product principles (these decide trade-offs)

1. **Find first, file never.** No feature should require someone to file a message by hand before it is useful. Virtual views, AI bundles and facets do the sorting. Folders are just one more facet.
2. **Every number is a door.** Any count, bar, slice, cell or heatmap square anywhere in the UI can be clicked and opens the exact list of messages behind it. A chart you can't drill into is a bug.
3. **Show the query.** Natural-language search, AI reports and lenses all compile to a visible, editable query in the same language. AI never hides its filter.
4. **AI proposes, people dispose.** AI output is labelled, carries a confidence level and can be explained and reversed. Bulk acceptance is one click, and so is undo.
5. **Keyboard at the speed of thought.** Every action is reachable from the command palette, and the common ones have single-key shortcuts.
6. **Privacy by architecture.** Mail never leaves the deployment. Admins operate the system without reading mail. Tokens are scoped. AI calls are logged per user.
7. **Fast at five million.** Design targets assume up to 5 users, and mailboxes that grow past 5M messages each (G-05, G-05a). Nothing in the UI may scale linearly with mailbox size.
8. **The IMAP server is the source of truth.** Postgres is a rebuildable cache plus the user's own layer (tags, lenses, reports, AI results). Dropping the cache loses no mail and none of the user's own work, only time.

## 5. Success metrics (measured in Phase 9 hardening)

| Metric | Target |
|---|---|
| Time from login to an interactive list (warm cache) | < 1.0 s p95 |
| Keyword search, 5M messages, faceted | < 300 ms p95 server time |
| Hybrid (keyword+semantic) search | < 800 ms p95 (after the M1 Pro benchmark, G-20) |
| Opening a message (cached) | < 150 ms p95 |
| Initial sync throughput (metadata+text) | ≥ 300 msg/s per user |
| New mail visible after delivery | < 5 s (IDLE/NOTIFY) |
| Search quality | Wanted message in top 10 within 3 s, on the written question set (P-2a) |
| Thread briefing (model sized for 32 GB M1 Pro, 30-message thread) | first-token target set after benchmark (G-20) |
| WCAG | 2.2 AA |

## 6. Glossary

| Term | Meaning |
|---|---|
| **Lens** | A saved, live query: a smart playlist. It appears in the sidebar with a live count and a sparkline. |
| **Tag** | A user-defined label. One message can carry many. Stored in the app only; IMAP keywords set by other clients are imported. |
| **Case** | A manually curated collection of messages, with notes, ordering and an export profile. |
| **Bundle** | A system triage group (Human, Newsletters, Receipts, Notifications, Outreach, Automated, Security…) assigned by rules and AI. |
| **Taxonomy** | A tree of categories (`finance/invoices/disputed`). Taxonomies can be system, user or report-generated. |
| **Classification** | Membership of a message in a category, with source, confidence and status (suggested/accepted/rejected). |
| **Entity** | An extracted person, org, amount, date, document ID, IBAN, tracking number, etc. Entities are facetable. |
| **Briefing** | An AI summary of a thread: decisions, open questions, files, with citations. |
| **Synthesis** | An AI aggregation over a result set: dates, figures, action items, with citations. |
| **Report** | A saved analytical definition (scope + dimensions + measures + visuals) that can be run live or as a snapshot. |
| **Content** | A unique message body (deduplicated by hash). Copies of a message in several mailboxes share one content record and are processed by AI once. |
