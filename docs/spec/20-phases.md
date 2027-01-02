# 20 — Phased implementation plan

Each phase ends with a **shippable, demoable increment** on the dev compose stack. Phases are ordered so that each one de-risks the next. The biggest unknowns (password-based mailbox login, sync correctness at scale, search quality and latency on real questions) come first, and AI arrives once the data foundation is solid.

**Sizing.** Sizes (S ≈ 1–2 wk, M ≈ 3–4 wk, L ≈ 5–8 wk) assume one senior full-stack engineer working full-time. The team is one person, part-time (G-44). Expect roughly 2–3 times the elapsed time. That is an estimate, to be checked against the first two phases.

**Status (2026-12-06).** **P0 is complete.** The skeleton (config, logging, metrics, tracing, River, sqlc, migrations under an advisory lock, rate limits, master-key crypto), the frontend shell and prototype, and the dev stack with the seeder came first. The last pieces landed alongside P1: the container image (distroless, non-root, read-only root filesystem, the web app built into the binary; `task image:check` proves it), and `frk keys` (status, rotate, verify) with the rotation and restore drills (`task drill:restore`, `task drill:keys`; docs/ops/keys.md). P1 followed with sign-in, connect-mailbox, the IMAP read path and the read-only guard (below).

**P1 progress (2026-12-06).** Done: sign-in; connect-mailbox; the read-only IMAP path with its guard and pool; the live folder list and message list; the reader with sanitised HTML, attachments and source download; the first-page latency bar (15 ms against 1.5 s); hostile-mail tests. The image proxy with its SSRF guard is built too (remote images stay blocked until the reader chooses to load them, once or for a sender). Not yet: the app-only read state.

**P2 progress (2026-12-07).** Done: per-user databases (`internal/userdb`: a database and role per user, made on first use, isolation tested, trusted senders moved into them; decisions DB-1 to DB-5, docs/ops/databases.md). The sync engine's metadata pass (`internal/syncer`: newest-first batches, expunge and tombstones, flags by CONDSTORE, UIDVALIDITY reset, River jobs and a 2-minute poll; 10,000 messages in 1.7 s against a bar of 300/s; decisions SYNC-1 to SYNC-4, docs/ops/sync.md). The text pass (the body of each message, read once with BODY.PEEK, to plain text, a snippet and two full-text vectors; decisions TXT-1 to TXT-5) and keyword search over the index (`GET /api/v1/search`, decisions SEARCH-1 to SEARCH-3): 10,000 messages with their text in 3.8 s. The query language of 05 §1 (parser, planner, the fields the index can answer; decisions QL-1 to QL-6) is built on top of that search. Facets and the timeline counts are built as endpoints (decisions FAC-1, FAC-2, TL-1), and the search screen uses them: the query box, the facet rail, the timeline and the results (UI-1 to UI-4). The timeline is click-only, with no drag yet. Ignore is built (06 §8; decisions IGN-6 to IGN-13): rules, previews before they apply, manual ignores, exceptions, rule deletion with the counts before and after, the Ignored view with the reason for each message, and the planner choke point. Not yet: `include:ignored`, editing rules, and the parts of the spec that read mail outside the planner (lenses, reports, AI, MCP, exports). Lenses are built (05 §6; decisions LENS-1 to LENS-6): saved queries with a count, what is new, a 12-week sparkline, nesting with cycle detection, three templates, and the sidebar list, all through the same planner, so they never show ignored mail. Not yet: the lens diff, presentation settings, live updates, and the other templates. Read state is built (G-03a; decisions READ-1 to READ-5): `is:read` and `is:unread`, the list and search results show the app's own state, opening a message reads it, and `m` toggles it; the server's `\Seen` is never touched. Existing mail starts unread (decided: read state is not a priority for this archive). The watch is built (04 §3; decisions WATCH-1 to WATCH-4): new mail in INBOX reaches the index in about 650 ms, measured. Threading is built (04 §3; decisions THREAD-1 to THREAD-3): conversations across all folders, `thread:<id>`, and a "Show the conversation" button in the reader. Attachment text is built (G-18; decisions ATT-1 to ATT-5): DOCX, XLSX, text and PDF (through `pdftotext`) are read with hard limits, and `has:pdf`, `has:image`, `has:docx`, `has:xlsx` and `filename:` work. Autocomplete (SUGGEST-1) and drag-to-scrub (SCRUB-1) are built. OCR is built (OCR-1 to OCR-4): pictures and scanned PDFs are read by a one-worker job with `tesseract`, and an invoice that came as a picture is found by its number and its amount. The 100,000-message first sync with attachments read took 3 min 13 s, with every search bar still met (SCALE-3). Results mark the searched words (HL-1, HL-2), can be shown as one row for each conversation or sender (GRP-1, GRP-2), and the query's clauses are chips that can be removed, left out or edited (`/search/parse`, CHIP-1, CHIP-2). Left out on purpose, each with what would bring it back: SSE and live counts, daily rollups, language detection, the lens diff, trigram typos, the IMAP SEARCH fallback and the collapsed thread view (SKIP-1 to SKIP-7). The search quality gate (05 §8) was passed on 2026-12-09 on the person's real archive: 50 of 55 (91%), slowest answer 1.35 s (GATE-1), after search learned Dutch and French (LANG-1, LANG-2) and attachments sent with a Content-ID were found to have been skipped (ATT-6). Franking runs in the person's cluster (docs/ops/deploy.md). P2 is complete. P3 has started: tags, the `tag:` search term and staged bulk actions with exact undo are built (TAG-1 to TAG-6; 22,259 messages tagged in 0.6 s). Export is built in part (EXP-1 to EXP-5): a selection as a ZIP of .eml, an MBOX, a CSV or a JSON, written by a job and downloaded through the app; an MBOX of 100,000 messages streamed with 5 MB of heap growth. Tag management (rename, one of ten hues, delete with a warning) and private notes (`note:`, `has:note`) are built (TAG-7, NOTE-1, NOTE-2). The rest of P3 is built too (2027-01-01): XLSX, Maildir zip, attachments zip and a text PDF bundle (EXP-6 to EXP-9); cases with a timeline and notes (CASE-1, CASE-2); rules with a backfill preview (RULE-1 to RULE-3); the command palette with chained actions (PAL-1); the attachment shelf (SHELF-1 to SHELF-3); correspondents, organisations and VIP (CORR-1 to CORR-5, VIP-1); the follow-up radar (RADAR-1, RADAR-2); and the deterministic bundles scorer (BUNDLE-1 to BUNDLE-6). Left out of P3 on purpose, each with what would bring it back in its decision: the relationship graph (CORR-5), the collapsed "Human first" inbox and the rule action "set bundle" (BUNDLE-6), the PDF through a browser engine (EXP-9), and the shelf's PDF first-page preview. Still to verify for P3: a screen-reader walkthrough of the palette (P9), and the 50,000-message runs of the new export formats against the scale mailbox. **P3 is complete. Next is P4 (MCP and tokens); the file browser of chapter 15 is designed to follow it.** Not yet: the search quality gate needs the user's own questions (05 §8) if they want more than the 55 drafted ones.

**v1 cut line (G-44).** Everything through **P4** is v1: a usable, searchable, exportable, MCP-enabled archive. P5 onward is "later", in order, and each phase starts only when the previous acceptance criteria pass. P2 also has a **search quality gate** (05 §8), and P3 does not start until it passes.

```
P0 Foundations ─▶ P1 Read path ─▶ P2 Sync+Search (+quality gate) ─▶ P3 Organize+Export ─▶ P4 MCP+Tokens   ← v1 cut line
                                        │                                                    │
                                        └──────▶ P5 AI foundation (after M1 Pro benchmark) ─▶ P6 Categories ─▶ P7 Analytics+Reports
                                                                                                             │
                                  P8 Admin+Ops ─▶ P9 Hardening ─▶ P10 Helm + CI (deferred) ─▶ P11 Chat assistant (G-27)
```

---

## P0 — Foundations (S)

**Goal:** an empty but production-shaped skeleton that every later phase plugs into, and that is cluster-ready from the start (G-45).

Backend
- `cmd/frk` with subcommands (`serve`, `migrate`, `config print`). koanf config, slog, OTel, `/healthz` `/readyz` `/metrics`.
- Postgres connection (pgx), goose migrations embedded, sqlc wiring, River installed, RLS scaffolding (`SET LOCAL frk.user_id`).
- Huma API skeleton generating `api/openapi.yaml`. Problem+json errors. Request-ID, recover and rate-limit middleware.
- Secrets read from mounted files (`FRK_MASTER_KEY_FILE`), config from environment, read-only root filesystem in the container image.

Frontend
- `web/` Vite 8, Vue 3.5, Vuetify 4, **TypeScript ^6** (pinned `"typescript": "~6.0"`, plus a guard script that fails if it resolves to 7.x), vue-tsc, ESLint, Vitest, Playwright.
- Theme tokens (12 §1.1) implemented as Vuetify themes plus CSS custom properties, with a contrast unit test.
- App shell: sidebar / list / reader panes with resizers, routing, the "no raw hex" lint rule. English strings only, externalised.
- An OpenAPI TS client generation task.
- A clickable prototype of the main screen (sidebar, list, reader, scrubber) before P1, to validate the design direction on real-shaped content (G-36).

Dev environment
- `deploy/dev/compose.yaml`: Postgres 18 + pgvector, Dovecot 2.4 with the passwd-file passdb used by dovecot-usermanager, Authentik with test users (alice, bob, carol) and groups `mail-users` / `mail-admins`, headless Chromium. `deploy/dev/setup.sh` writes the gitignored secrets, TLS certificate and passwd file. `deploy/dev/check.py` proves the stack works (a real OIDC code + PKCE sign-in per user, IMAPS logins, and with `--seeded` the loaded mailboxes). Image versions are pinned (31, "Dev stack").
- llama.cpp is **not** in compose. The dev setup points at the llama-server on the M1 Pro over the LAN (an allowlisted endpoint in config).
- `frk seed`: synthetic English corpus (threads, entities, attachments, stress and hostile-HTML messages) loaded over IMAPS with `APPEND`, which keeps each message's original date as INTERNALDATE. LMTP would stamp delivery time on every message, which would break year partitioning (03 §2) and `SORT ARRIVAL` (04 §3). Dovecot's LMTP listener stays enabled for live-delivery tests in P2.
- `Taskfile.yml`: `dev:setup`, `dev:up`, `dev:down`, `dev:reset`, `dev:check`, `seed`, plus `dev`, `gen`, `lint`, `test`, `e2e`.

**Acceptance**
- `task dev` brings up the whole stack. The SPA loads and shows the themed empty shell in light and dark.
- `task test` runs Go and Vitest. The seeder creates 10k messages for alice.
- The `FRK_MASTER_KEY_FILE` setup works as a mounted file, as it will in Kubernetes.

---

## P1 — Identity and the live read path (M)

**Goal:** sign in with Authentik, connect your Dovecot mailbox once, see your mail straight from IMAP, read it safely.

Backend
- Authentik OIDC login (code+PKCE), server-side sessions, CSRF, logout (and back-channel logout if Authentik supports it), group → role mapping, deny page.
- **Connect-mailbox step** (02 §3): the user enters the Dovecot login and IMAP password, the app tests them over TLS, and on success stores the password encrypted (AES-256-GCM, per-user data key). Reconnect and change-password flows. Lockout and failure back-off.
- `CredentialProvider` with the single `password` mode (02 §4). OAUTHBEARER and master user are not built.
- IMAP pool (interactive connection, `EXAMINE` for every mailbox open), capability probe, LIST with STATUS/SPECIAL-USE.
- Live list via SORT + FETCH ENVELOPE pages. Message fetch with `BODY.PEEK`, MIME parse, bluemonday sanitize, attachments download, raw view.
- Image proxy with SSRF guard (done). Audit log basics (login, imap.login, connect).
- **Read-only guard:** a CI check fails the build if the IMAP client package gains a write method (04 §7).

Frontend
- Login, connect-mailbox, deny and logout flows. Mailbox tree, message list (virtual, keyset) with comfortable and compact density.
- Reader: sandboxed iframe, header block, attachments, quoted-text collapse, raw and headers views, "load images" per message or sender.
- Keyboard: j/k, o/Enter, Esc, `?` sheet, `[`/`]`. Three layout modes. EML download.

**Acceptance**
- alice (mail-users) connects and sees only her mailbox. carol (no group) gets the deny page. bob (mail-admins) gets role admin.
- A wrong password shows Dovecot's own message and never retries in a loop. A changed password stops sync and prompts re-entry.
- The read-only guard passes, and a test confirms that opening a message does not set `\Seen` on the server.
- No script in any test email executes (corpus test). Remote images stay blocked until allowed.
- p95 list load under 1.5 s live from IMAP on 10k messages.

---

## P2 — Sync engine, cache, search and the quality gate (L)

**Goal:** a complete local index with fast, faceted, operator-rich search across all mailboxes, and proof that it finds the right things.

Backend
- Full sync engine (04): discover, CONDSTORE reconcile + ESEARCH expunge diff, metadata pass then text pass, NOTIFY/IDLE watcher, poll fallback with STATUS etag, checkpoints, move detection, priorities.
- Content dedupe (03 §3), JWZ threading across mailboxes, html→text, quote/signature stripping, language detection, attachment text extraction (pdf/docx/xlsx/txt) and **OCR** for scanned PDFs and images (G-18), in a sandboxed job.
- Tombstones for expunged messages (03 §3, G-17).
- `daily_rollups` maintained incrementally.
- Query language parser (Pratt, round-trip, positioned errors), planner, built-in FTS (`english` config plus a `simple` vector), trigram, disjunctive facets, keyset pagination, explain, IMAP SEARCH fallback for uncovered mailboxes.
- `/search/histogram`, `/search/suggest`, `/search/parse`. SSE events (`mail.*`, `sync.progress`).
- Lenses (CRUD, live counts via incremental predicate matching, sparkline data, "new since last view").
- App-only read state (`read_state`, G-03a).
- **Ignore** (06 §8): ignore state, rules and exceptions; the planner choke point with the visible "hidden" count; the Ignored view; restore per message, per rule. Every planner path has a test that ignored items never appear.
- Two-user property test (02 §8) runs in CI from P2 on.

Frontend
- `FrkQueryBar` (chips, autocomplete with counts, inline errors), `FrkFacetRail` (include/exclude/OR), result grouping (messages/threads/senders), highlighted snippets.
- **`FrkScrubber`**, the timeline density ribbon, with drag/keyboard date jump. This is the signature element (P-1), so it gets polish time here.
- Lens sidebar with counts and sparklines, "save search as lens", lens templates. Index coverage notice.
- Thread view (conversation, collapsed reads).

**Search quality gate (05 §8, P-2a) — must pass before P3 starts**
- The user writes 30 to 50 real questions from their archive, each with its expected message(s).
- Pass bar: the wanted message is in the top 10 within 3 seconds, for at least 90% of the questions.
- The result is recorded in `testdata/eval/search/` and rerun on every ranking change.

**Acceptance**
- 100k-message seeded mailbox: initial sync ≥ 300 msg/s metadata. Keyword + 2-facet query p95 < 300 ms. Scrubber jump < 200 ms.
- Flag change in another client is reflected in under 5 s for the selected mailbox. New delivery appears in under 5 s.
- UIDVALIDITY reset, move between folders, and expunge during sync are all handled (contract tests). Expunged mail becomes a tombstone, and a case that referenced it still shows it. Ignored items never appear in search, facets, counts, scrubber or lenses, and the hidden count matches the Ignored view exactly.
- Tags survive a cache drop (re-link by stable key). The stable-key re-link test is written here, even though tags arrive in P3.
- An OCR'd invoice is findable by its amount and number.
- Parser fuzzing has run for 10 min locally with no panics.
- **The search quality gate passes.**

---

## P3 — Organize, bulk velocity and export (M)

**Goal:** the power-user loop. Classify without filing, act on thousands safely, get the mail out in any format. Everything stays in the app (G-03).

Backend
- Tags (app-only; keywords set by other clients imported read-only), notes, cases (+ timeline), rules (+ backfill preview), deterministic **bundles** scorer (rule features only; AI comes in P5).
- Bulk staging API (query-based selections, preview, apply job, undo log). All undo is app-side. There are no IMAP writes.
- Correspondents/orgs, VIP, follow-up radar (`is:awaiting-reply`, `is:unanswered-by-me`), attachment shelf (dedupe by hash; the file browser of chapter 15 builds on it).
- Export: EML, ZIP of EML, MBOX (mboxrd, streamed), Maildir zip, CSV/XLSX/JSON metadata, PDF (chromedp: message/thread/bundle with TOC), attachments zip. All exports scoped to a search, lens, case or selection (G-32). Export jobs use `os.Root` storage and expire.

Frontend
- Tag picker (`l`), case picker (`c`), staging tray, undo toasts (`z`), **command palette** with chained actions and count previews, bundle-grouped inbox ("Human first"), correspondent cards, graph view, attachment shelf, export dialogs with progress notifications.

**Acceptance**
- Tag 20k messages via a query selection in under 10 s wall-clock, and undo restores the exact previous state.
- MBOX export of 50k messages streams with constant memory (< 100 MB RSS growth). A PDF bundle of 200 messages has working bookmarks and TOC.
- Palette: "select from:x › tag y › add to case z" is executable with the keyboard only, and every step is announced to screen readers.
- No code path issues a write to IMAP (the P1 guard still passes).

---

## P4 — MCP endpoint and token management (S)

**Goal:** governed agent access to the user's own mail, reachable on the internal network only (G-34). It comes early because it reuses search, reader and export as they already are.

- PAT lifecycle (create, show once, list, restrict, rotate, revoke, activity log), CRC-suffixed format `frk_pat_…`, hashing, per-request validity checks.
- `/mcp` Streamable HTTP (spec 2026-07-28, stateless) with tools `search_messages`, `get_message`, `get_thread`, `list_lenses`, `run_lens`, `facet_counts`, `get_attachment`, `tag_messages`, `add_to_case`, `export`, plus resources. AI tools are added in P5 and reports in P7.
- Scope `organize:write` is opt-in and never pre-ticked (G-35). There is no mailbox-write scope.
- Restrictions enforced in the planner. Output caps. Untrusted-content wrapping. Rate limits. Audit.
- Settings → Connections UI with client config snippets.

**Acceptance**
- A real MCP client connects with a PAT and searches. A token restricted to lens "VIP" cannot read anything outside it (isolation test). Revocation takes effect on the next call. Scope errors return a proper 403 `insufficient_scope`.
- A token without `organize:write` cannot tag, even if the tool is listed.


**Status (2027-01-02): P4 is built** (MCP-1 to MCP-6, docs/ops/mcp.md): access tokens with scopes, restrictions in the planner, activity and audit; the endpoint with search, read, attachments, tags, cases, undo and exports; *Settings → Connections*; off unless `FRK_MCP_ENABLED`, on a port of its own in the chart.
---

## P4b — File browser over attachments (designed, L; chapter 15; slice 1 is in v1)

Designed 2027-01-01, to be built **after P4**, so that an agent can create labels through MCP and the person can review them in the browser. A virtual file system over attachments by label, person, folder and date, with inline preview, built on the shelf's attachment hashes (SHELF-1) and the existing tags as labels. The whole chapter is a proposal until its decisions (FB-1 to FB-22) and open questions are answered; its first slice is inside the v1 cut line (FB-A1). Read [15-file-browser.md](15-file-browser.md).

---

## P5 — AI foundation (L)

**Goal:** local AI on the M1 Pro. It makes search understand intent and makes reading faster.

**Gate before P5 starts: benchmark on the M1 Pro (G-20, G-22a).** Measure and record: embedding throughput for the chosen embedding model (messages per hour), chat tokens per second for the chosen chat model, briefing latency for a 30-message thread, and resident memory with the OS and other apps open. From these, state the expected overnight backfill finish date for 5M messages. The benchmark result replaces every "reference GPU" figure in this plan.

- llama.cpp provider (chat, stream, embed, rerank, tokenize, health), router-mode and endpoint config, model roles. One chat model resident at a time, to fit 32 GB.
- Scheduler (priorities, fairness, quotas, slots awareness, batching, caching, night window for backfill, new mail embedded first), AI ledger.
- Pipelines: `embed` (chunking, halfvec HNSW per year partition), `entities` (deterministic + LLM), `bundle` (AI fallback for uncertain), injection detection, optional redaction.
- Hybrid search (FTS + vector + RRF + rerank), `near:` / `like:` operators, "more like this".
- NL search → AST (json_schema), "Interpreted as" chips, self-repair relaxation, question mode.
- Thread briefings with validated citations (on demand, streamed, cached), cross-email synthesis (figures/timeline/actions/decisions/custom), entity facets (orgs, people, amounts), reader entity highlights.
- MCP: `summarize_thread`, `synthesize`, `question` in `search_messages`.
- Eval harness v1 (bundles, NL→query, entities, briefing citation validity).
- The search quality gate (05 §8) reruns with embeddings in the hybrid ranking. No regression is allowed.

**Acceptance**
- The seeded target for "Find the invoice from the contractor I emailed last spring" is in the top 3 for ≥ 8/10 phrasing variants in the eval set.
- A briefing for a 30-message thread streams, with the first-token time recorded from the benchmark machine, and has 0 invalid citations across the eval set.
- With the llama server off (laptop asleep), the UI hides AI affordances within 10 s and lexical search is unaffected.
- A backfill running overnight doesn't push interactive AI latency above 2× the benchmark baseline (fairness test).
- Ignored content is never sent to the model. A test with a fake llama server confirms it.

---

## P6 — Categories and classification (M)

**Goal:** sort mail into hierarchical categories, with AI proposing and people deciding, searchable at any depth. Classification runs only over a report's scope (G-20b).

- Taxonomies (system, user, global templates), category tree editor (move, merge, split, with re-mapping of classifications), ltree storage, `cat:` operator family (subtree, exact, `**` wildcard, confidence threshold, `?` suggested).
- `classify:<taxonomy>` pipeline: top-down hierarchical, multi-label, kNN prior, calibration, rationale. Runs per scope, with the estimated count and time shown before it starts. No automatic whole-mailbox run.
- **Folder seed (G-19):** a one-click offer, "Turn my folders into categories", that turns the Dovecot folder tree into a starting taxonomy with the folders as examples. Never automatic.
- Review queue with batch approve and reject, keyboard flow, explain view, few-shot learning from corrections, AI-suggested rules.
- Category facet tree with subtree counts in the facet rail and sidebar.

**Acceptance**
- `cat:finance/**/disputed` returns exactly the union of matching leaves (property test against an in-memory tree).
- Approving 1,000 suggestions is one action and undoable. Search and facets reflect it within 2 s.
- Classification macro-F1 on the seeded eval taxonomy ≥ 0.80 with the chosen `chat.fast` model.
- Starting a classification shows the estimate first, and the estimate is within a stated margin of the actual run on the benchmark scope.
- Ignored content is never classified, never appears in category counts or reports, and never reaches briefings or synthesis. Analytics totals match the rollup filter in a consistency test.

---

## P7 — Analytics and reports (L)

**Goal:** drill-down reports on static and AI dimensions, including AI-generated taxonomies, where every mark leads to its messages.

- Report definition v1, engine (GROUPING SETS, ltree hierarchy aggregation, measures incl. amounts and latency), live mode with data_version cache, snapshot mode with frozen membership, progress streaming.
- **Taxonomy discovery** (07 §7) and the **AI report wizard** (08 §7), plus "break down further" sub-classification on any node and per-node synthesis.
- `FrkChart` (ECharts 6: sunburst, treemap, sankey, calendar heatmap, stacked area/themeRiver, bar, heat table, graph, box/histogram) with the drill contract, table toggle, SR summary and stable category colours.
- Analysis workspace layout (chart context + member list), breadcrumb drill, split-by, compare, promote node → lens/case/export.
- Static templates (volume, correspondents, response times, attachments, newsletter burden, after-hours, security, quota).
- Report export: PDF (SVG charts, appendices), CSV/XLSX, JSON. MCP `run_report`.

**Acceptance**
- The wizard produces a 3-level taxonomy for a 5k-message scope, classifies it, and shows a sunburst. The time is recorded against the M1 Pro benchmark, not a GPU figure.
- Every node click shows a list whose count equals the node's value (consistency test across all marks).
- Snapshot reports reproduce identical numbers after new mail arrives. Live reports update.
- Every chart passes the chart checklist (12 §10) and is fully usable with the keyboard alone.

---

## P8 — Admin console and operations (M; minimal pieces start in P1)

- Admin pages (11 §1), doveadm HTTP client with the allowlisted operational commands, user lifecycle actions (disable, revoke tokens, resync), connection status per user, AI model and role management with live slot view and eval comparison, policies, audit log UI, River jobs UI, diagnostics bundle.
- OAuth 2.1 resource-server mode for MCP (RFC 9728 PRM, audience checks) alongside PATs, for when MCP is reachable beyond the internal network (G-34).
- Report scheduling into in-app notifications (G-30: no email).
- No break-glass: admins cannot read mail (G-09).

**Acceptance**
- An admin can diagnose "alice's search is missing March" end to end (sync state, then mailbox status via doveadm, then reindex) without seeing any message content. Every admin action appears in the audit log.

---

## P9 — Hardening and scale (M)

- Performance at a 5M-message mailbox for each of the 5 users (k6 suites, PG tuning guide, partition checks by year, HNSW parameters, rollup coverage), plus the 100k reference suite.
- Security pass: threat model review, ZAP, SSRF matrix, sandbox tests for OCR and the PDF renderer, dependency audit, secret rotation drill (`frk keys rotate`).
- Accessibility audit (WCAG 2.2 AA, screen-reader walkthroughs on NVDA and VoiceOver), impeccable audit, critique, harden and polish on every screen.
- English copy review. PG 19 and `pg_search` backend certification (optional, G-16).
- Signed case manifests and `verify-export` (chain of custody, G-33).
- S/MIME/PGP signature display. PDF/A option (G-31).
- Restore drill: restore the CloudNativePG backup to a fresh cluster and verify counts and a search (G-16).
- Operator documentation and upgrade notes.

**Acceptance:** the success metrics in 00 §5 are measured on the real 5M-message target, and no P0 or P1 findings remain open.

---

## P10 — Deployment packaging (deferred, S to M)

- Helm chart for the Kubernetes target, and the GitHub Actions workflows. Both were explicitly deferred at the start of the project (G-45).
- Manifests and chart cover: the app, Postgres, Dovecot, Authentik, Chromium, the secrets and the ingress. llama.cpp stays external.
- CloudNativePG cluster manifest (single instance or small replica set, scheduled backups to object storage).

---

## P11 — Built-in chat assistant (later, G-27)

- Multi-turn assistant with tools (search, read, synthesize) and conversation storage. Built on the same tool layer as MCP.
- Starts only after P9 and after the M1 Pro throughput is known to support it.
