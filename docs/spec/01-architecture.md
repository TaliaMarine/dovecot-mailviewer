# 01 — Architecture and technology stack

## 1. System context

```
                 ┌──────────────────────── Browser (Vue 3 + Vuetify 4 SPA) ───────────────────────┐
                 │  reader · search · lenses · reports · admin       cookie session (BFF), SSE   │
                 └───────────────────────────────▲───────────────────────────────────────────────┘
                                                 │ HTTPS  /api/v1  /events  /auth
MCP clients ── Bearer PAT / OAuth ──▶ /mcp       │
                                     ┌───────────┴──────────────────────────────────────────────┐
                                     │             frk (single Go 1.27 binary)            │
   OIDC IdP ◀── code+PKCE, refresh ──┤  api · auth · search · reader · export · mcp · admin     │
 (Authentik)                         │  ───────────── internal bus (in-proc + PG LISTEN) ─────── │
                                     │  workers: sync · text · ai · reports · exports · rollups │
                                     └──────┬──────────────┬──────────────┬─────────────┬───────┘
                                            │ IMAPS        │ pgx           │ HTTP         │ HTTP
                                       ┌────▼────┐   ┌─────▼──────┐  ┌────▼─────────┐ ┌─▼──────────────┐
                                       │ Dovecot │   │ PostgreSQL │  │ llama.cpp    │ │ Chromium (PDF) │
                                       │ IMAP +  │   │ + pgvector │  │ llama-server │ │ chromedp or    │
                                       │ doveadm │   │ + ltree    │  │ router mode  │ │ Gotenberg      │
                                       │ HTTP API│   │ + River    │  │ chat/emb/rr  │ └────────────────┘
                                       └─────────┘   └────────────┘  └──────────────┘
```

- **Modular monolith:** one binary, one container image. `--roles=api,worker,scheduler` lets an instance run the HTTP API only, workers only, or both (default `all`). It scales horizontally: API replicas are stateless (sessions in PG), and workers coordinate through River and PG advisory locks.
- **Internal bus:** domain events (`mail.added`, `mail.flags`, `classification.changed`, `job.progress`…) are published in-process and fanned out across replicas with Postgres `LISTEN/NOTIFY`, which drives the SSE `/api/v1/events` stream per user.
- **No Redis, no Kafka.** Postgres is the only stateful dependency besides Dovecot. Fewer moving parts suits a self-hosted product.

## 2. Repository layout

```
/cmd/frk/            main: serve | migrate | keys | cache | user | eval | seed
/internal/
  config/                   koanf: file + env (FRK_*) + flags; validated at boot, printed redacted
  httpx/                    router (net/http ServeMux patterns), middleware: reqid, recover, authn, csrf, ratelimit, otel
  auth/  oidc/ session/ rbac/ tokens/
  imap/  pool/ sync/ reconcile/ creds/
  mail/  parse/ sanitize/ text/ thread/ quote/
  store/ (sqlc gen) migrations/ rls/
  search/ query/ plan/ lexical/ vector/ facets/ lens/
  ai/    provider/ (llamacpp, openai-compatible) scheduler/ prompts/ (versioned .tmpl + schemas) pipelines/
  classify/ taxonomy/ entities/ bundles/
  reports/ engine/ dims/ measures/ snapshot/
  export/ pdf/ mbox/ eml/ maildir/ csv/
  mcp/                      tools, resources, auth glue
  admin/  doveadm/
  events/ sse/
  audit/  telemetry/        slog JSON, OpenTelemetry traces/metrics, Prometheus /metrics
/web/                       Vue SPA (see 12-frontend); built assets embedded via embed.FS
/api/openapi.yaml           generated from Go (Huma) — source of the TS client
/deploy/dev/                docker compose: dovecot, authentik, postgres, chromium (llama.cpp runs outside, on the Mac)
/deploy/k8s/                Kubernetes manifests for the target cluster; Helm chart deferred to P10
/testdata/corpus/           MIME torture corpus, synthetic mailbox generator
/docs/spec/                 this specification
Taskfile.yml                dev, test, lint, gen, e2e, seed  (stands in for CI until GHA phase)
```

## 3. Technology stack (verified 2026-11-28)

| Layer | Choice | Version | Notes and flags |
|---|---|---|---|
| Language | **Go** | 1.27.x (`go 1.27` in go.mod) | Uses `encoding/json/v2`, std `uuid`, `testing/synctest` + `httptest.NewTestServer`, `goroutineleak` profile, `os.Root` for export dirs |
| HTTP/API | stdlib `net/http` ServeMux + **Huma v2** | latest | Code-first OpenAPI 3.1, validation, problem+json errors. Generates `api/openapi.yaml` |
| OIDC | `coreos/go-oidc/v3` + `x/oauth2` | v3.21 | Authentik as the IdP (G-06) |
| IMAP | `emersion/go-imap/v2` | v2.0.0-beta.9 | ⚠ Beta, and no client QRESYNC. Pin the version and wrap it behind `imap.Client` interfaces. Has a contract test-suite against real Dovecot |
| MIME | `emersion/go-message`, `go-sasl` | v0.18.2 | `go-message` gets few updates. Our parse layer wraps it for charset/robustness fixes |
| Sanitize | `microcosm-cc/bluemonday` | 1.0.27 | Server side. Client adds DOMPurify + sandboxed iframe |
| DB | **PostgreSQL 18** on the CloudNativePG operator (G-16) | 18.x | PG 19.0 is 9 days old and pg_search has no PG19 build yet. Target 18 and test 19 in phase 9 (G-16) |
| Extensions | pgvector, ltree, pg_trgm, unaccent | pgvector 0.8.7 | `halfvec` HNSW plus iterative index scans for filtered kNN |
| Optional BM25 | ParadeDB `pg_search` | 0.27.x | ⚠ AGPL-3.0, PG15–18 only. Optional backend, off by default |
| Driver / SQL | `jackc/pgx/v5` + **sqlc** | 5.13 / 1.31 | |
| Migrations | **goose** | v3.30 | SQL files, embedded |
| Jobs | **River** | v0.51 | Transactional enqueue. ⚠ Pre-1.0, MPL-2.0 |
| Config | `knadh/koanf` | v2 | |
| Logs/metrics/traces | `log/slog`, OpenTelemetry, Prometheus | | |
| LLM | **llama.cpp `llama-server`** (router mode) | pin build tag (e.g. `b128xx`) | OpenAI-compatible chat/embeddings, Jina-style `/v1/rerank`, `json_schema`/GBNF, tools via `--jinja`, `/metrics`, `/slots` |
| MCP | `modelcontextprotocol/go-sdk` | v1.8.0 | Spec **2026-07-28** (stateless). `auth.RequireBearerToken`, RFC 9728 PRM handler |
| PDF | **chromedp** driving a headless Chromium sidecar (default), Gotenberg alternative | chromedp 0.24 | Real HTML fidelity. Untrusted HTML is rendered with JS disabled and the network off |
| Lang detect | `pemistahl/lingua-go` | | |
| Attachment text | `ledongthuc/pdf`, docx/xlsx readers for text; `tesseract` (English pack) for OCR of scans, run in a sandboxed sidecar | | G-18 |
| **Frontend** | **Vue 3.5** + **Vuetify 4.3** + Vite 8 + `vite-plugin-vuetify` 2.1 | | Stay off Vue 3.6 (RC). Vuetify 4 = MD3, CSS cascade layers, `system` theme default |
| TypeScript | **`typescript@^6`** (6.0.x) | | **Never 7.x** (vue-tsc breakage). Enforced with a `package.json` pin plus a renovate rule |
| Type check | `vue-tsc` | 3.3 | |
| Data fetching | `@tanstack/vue-query` | 5.x | Cache, retries, infinite queries for keyset pages |
| State | Pinia | 4.x | UI state only (selection, panes, palette). Server state stays in vue-query |
| Utilities | `@vueuse/core` | 15.x | `useMagicKeys`, `useVirtualList`, `useEventSource`, `useStorage` |
| i18n | `vue-i18n` | 11.x | English only at launch. Strings stay externalised so other locales can be added later |
| API client | `openapi-typescript` + `openapi-fetch` | | Types generated from `api/openapi.yaml` |
| Charts | **Apache ECharts 6** + `vue-echarts` 8 | 6.1 / 8.3 | Treemap/sunburst drill, sankey, calendar heatmap, graph, themeRiver. Apache-2.0 |
| Command palette | Vuetify labs `VCommandPalette` | | ⚠ Labs API. Wrapped in our `<FrkCommandPalette>` so we can swap it for reka-ui |
| Heatmap | ECharts calendar (primary). Vuetify labs `VHeatmap` for micro uses | | |
| Sanitizing | DOMPurify 3.5 | | |
| Testing | Vitest, Playwright, axe-core, `testcontainers-go` | | |
| Deployment | Kubernetes (target), Docker Compose (dev) | | G-45. Helm deferred to P10 |

### Why these and not…
- **ECharts over Highcharts:** comparable power (drill-down, treemap, sunburst, sankey, calendar), but Apache-2.0, where Highcharts needs a commercial licence. Over Chart.js: Chart.js lacks hierarchical charts and large-data modes. Over Observable Plot: Plot is still 0.x and has weaker interactivity.
- **Huma over hand-written OpenAPI:** the spec stays generated from the handlers. `ogen` (spec-first) is the alternative if the team prefers writing YAML (G-42).
- **River over asynq/temporal:** no Redis, and enqueueing in the same transaction as the data change makes "classification accepted → re-run report" consistent.
- **chromedp over maroto/typst:** emails are HTML. Only a browser engine reproduces them faithfully.

## 4. Runtime topology (target: Kubernetes; dev: compose)

| Service | Where | Image | Purpose |
|---|---|---|---|
| `frk` | cluster | ours (distroless, non-root, read-only FS) | api + workers |
| `postgres` | cluster, managed by the CloudNativePG operator (G-16), persistent volume, scheduled backups. **One database per user** (ISO-1) | `pgvector/pgvector:pg18` | data |
| `dovecot` | cluster | `dovecot/dovecot:2.4` with a `passwd-file` passdb (hashes `{SHA512-CRYPT}`). Accounts are managed by the separate dovecot-usermanager app, which edits the Secret that Dovecot mounts as a directory. | IMAP, read-only use by the app |
| `authentik` | cluster | `ghcr.io/goauthentik/server` | IdP with `mail-users`/`mail-admins` groups |
| `chromium` | cluster | `chromedp/headless-shell` | PDF rendering, network-isolated |
| `llama` | **outside the cluster**: the M1 Pro MacBook (32 GB unified memory) | llama.cpp `llama-server`, router mode | chat, embeddings, rerank. Reached over the LAN through an allowlisted endpoint. Not a cluster service |
| `seeder` | dev only | ours (`frk seed`) | synthetic English corpus: threads, entities, attachments |

Cluster requirements (G-45): stateless API pods, `/healthz` and `/readyz` probes, secrets mounted as files, read-only root filesystem, configuration by environment.

## 5. Cross-cutting conventions

- **Errors:** RFC 9457 `application/problem+json`. Each error has a stable `type` slug, mapped in the SPA to translated, actionable copy.
- **IDs:** opaque strings in the API (`msg_…`, `thr_…`, `lns_…`), never raw bigint. This prevents enumeration and keeps the internal schema free to change.
- **Time:** stored UTC. The API speaks RFC 3339. The UI renders in the user's timezone.
- **Context and cancellation:** every request carries a `context.Context`. A client disconnect cancels SQL and LLM calls (llama-server frees the slot).
- **Feature flags:** config-driven `features.*` (`ai`, `mcp`, `pg_search`, `raw_cache`) that the API exposes to the SPA, which hides the matching UI completely. There is no write flag: IMAP is read-only (G-03).
