# Specification: Franking, a Dovecot mail archive explorer

Status: **draft v0.2 (2026-11-28)**. Grill session in progress. Answers are recorded in [31-decisions.md](31-decisions.md), which overrides the chapters where they differ.

Stack: Go 1.27 · PostgreSQL 18 (pgvector, ltree) · Vue 3.5 + Vuetify 4 · ECharts 6 · llama.cpp (external, on a 32 GB M1 Pro) · Authentik (OIDC) · Dovecot 2.4 · MCP 2026-07-28.
Target: Kubernetes. Helm chart and GitHub Actions are deferred to P10. Scope: 5 users, mailboxes growing past 5M messages.
Principle: a viewer. It never sends mail, and it never writes to IMAP.

| # | Chapter | What it decides |
|---|---|---|
| 00 | [Vision, scope, principles](00-vision.md) | personas, in and out of scope, principles, success metrics, glossary |
| 01 | [Architecture and stack](01-architecture.md) | modular monolith, repo layout, verified versions, external llama.cpp, Kubernetes topology |
| 02 | [Identity and access](02-identity-and-access.md) | Authentik sign-in, group→role, connecting a Dovecot mailbox, stored encrypted password, RLS isolation |
| 03 | [Data model](03-data-model.md) | mirror / derived / user-owned data, content dedupe, year partitioning, tombstones, app-only read state |
| 04 | [IMAP sync](04-imap-sync.md) | pool hygiene, CONDSTORE/ESEARCH reconcile, IDLE, EXAMINE-only read-only guarantee, MIME and OCR, image proxy |
| 05 | [Search](05-search.md) | query language (incl. deep `cat:` paths), planner, hybrid ranking, NL search, facets, lenses, quality gate |
| 06 | [Organize](06-organize.md) | app-only tags, bundles, rules, cases, correspondents, follow-up radar, attachment shelf |
| 07 | [Local AI](07-ai.md) | llama.cpp provider, M1 Pro scheduling, pipelines, briefings, synthesis, folder seed, taxonomy discovery, injection defences |
| 08 | [Analytics and reports](08-analytics-reports.md) | report definition, dimensions, ECharts vocabulary, drill-down contract, AI report wizard |
| 09 | [Export](09-export.md) | EML/MBOX/Maildir/PDF/CSV, scoped exports only, PDF pipeline, redaction |
| 10 | [MCP and tokens](10-mcp.md) | Streamable HTTP endpoint on the internal network, PATs, scopes, tools |
| 11 | [Admin](11-admin.md) | admin pages, operational doveadm HTTP API, no content access |
| 12 | [Frontend and UX](12-frontend-ux.md) | "sorting room" tokens, layouts, components, safe email rendering, keyboard, bulk staging, quality gates |
| 13 | [HTTP API](13-api.md) | endpoint map, connection endpoints, selection object |
| 14 | [Security, ops, quality](14-security-ops-quality.md) | threat model, config, observability, testing, definition of done |
| 15 | [File browser](15-file-browser.md) | proposal: a virtual file system over attachments by label, person and folder, with inline preview; after P4 |
| 20 | [**Phased plan**](20-phases.md) | P0–P9 with acceptance criteria, v1 cut line after P4, P10 deployment, P11 chat |
| 30 | [**Grill questions**](30-grill-questions.md) | 45 questions with defaults; answered ones marked ✅ |
| 31 | [**Decisions log**](31-decisions.md) | every answer, and the spec changes it implies |
| — | [Research: reference apps](research/competitive-analysis.md) | SnappyMail, Dovecot-Admin, oxi, Rav, Dovecot capabilities, UX method references |

Conventions: `G-xx` refers to a grill question, `G-xxa` to a follow-up, and `NN §x` to a chapter section.
