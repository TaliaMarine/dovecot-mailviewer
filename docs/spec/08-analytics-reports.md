# 08 — Analytics and reports (static and AI dimensions, infinite drill-down)

## 1. Core idea

A **report** is a question asked of a **scope** of mail and answered with **visuals whose every mark is a door** to the exact messages behind it. Dimensions can be **static** (headers, dates, mailboxes, sizes, flags) or **AI-derived** (taxonomy categories at any depth, bundles, entities, sentiment, language).

AI-generated reports create their own taxonomy (07 §7). Each category and subcategory then permanently holds **its list of emails**, which can be searched with `cat:` like any other dimension and drilled down until there's nothing left to split.

## 2. Report definition (JSON, versioned, stored in `reports.definition`)

```jsonc
{
  "v": 1,
  "name": "Vendor mail 2025",
  "scope": { "query": "bundle:human OR bundle:receipt from:@*.be after:2025-01-01", "mailboxes": "all" },
  "mode": "live",                  // live (recomputed on open, incremental) | snapshot (frozen at run time)
  "taxonomy": { "id": "tx_812", "generated": true, "intent": "by project, then issue type" },
  "dimensions": [
    { "id": "d1", "kind": "category", "taxonomy": "tx_812", "level": 1 },     // project
    { "id": "d2", "kind": "category", "taxonomy": "tx_812", "level": 2 },     // issue type
    { "id": "d3", "kind": "time", "field": "sent_at", "grain": "month" },
    { "id": "d4", "kind": "field", "field": "from_domain", "top": 15, "other": true }
  ],
  "measures": [
    { "id": "m1", "agg": "count" },
    { "id": "m2", "agg": "sum", "field": "entity.amount", "currency": "EUR", "label": "Invoiced" },
    { "id": "m3", "agg": "median", "field": "reply_latency_hours", "label": "Median reply time" }
  ],
  "filters": [ { "dim": "d1", "exclude": ["other"] } ],
  "panels": [
    { "type": "sunburst", "dims": ["d1","d2"], "measure": "m1" },
    { "type": "stacked_area", "x": "d3", "series": "d1", "measure": "m1" },
    { "type": "bar", "x": "d4", "measure": "m2" },
    { "type": "table", "rows": ["d1","d2"], "cols": ["d3"], "measure": "m1", "heat": true },
    { "type": "synthesis", "kind": "figures", "per": "d1" }             // AI narrative per category
  ]
}
```

## 3. Dimension catalogue

| Group | Dimensions |
|---|---|
| **Time** | sent/received at grain hour/day/week/month/quarter/year, weekday × hour (punch card), business hours vs off-hours, relative age buckets |
| **People** | from address/domain/org, to/cc address/domain, direction (in/out/internal), participant count, correspondent tier (VIP/known/first-contact) |
| **Structure** | mailbox, special-use, thread size bucket, is-reply, has attachment, attachment type, size bucket, language, list-id |
| **State** | read/unread, flagged, answered, tags, cases |
| **Security** | SPF/DKIM/DMARC result, external vs internal, tracker count |
| **AI** | bundle, taxonomy level N or leaf, category path (any depth), entity kind/value (org, person, project, location), amount buckets/currency, sentiment, intent (request/info/approval/complaint…), "contains question", urgency |
| **Derived metrics** | reply latency (mine/theirs), response rate, thread duration, messages per thread, unanswered count |

Measures: count, distinct threads, distinct senders, sum/avg/median/p90 of numeric fields (size, amounts, latency), share of total, delta vs previous period.

## 4. Engine (`internal/reports/engine`)

- It compiles the definition to SQL over `contents ⋈ locations ⋈ classifications ⋈ categories ⋈ entity_mentions`, using `GROUPING SETS` so several panels come out of one scan.
- **Hierarchical aggregation** uses `ltree` (`subpath(path, 0, level)`). Every node of the category tree gets its subtree count and its own count, which sunburst/treemap and the deep drill need.
- **Live mode:** results are cached per `(report, data_version)`. `data_version` bumps on sync or classification changes within the scope (tracked through the event bus), so a report reopens instantly unless something changed.
- **Snapshot mode:** results plus the membership list (content IDs per cell) are frozen into `report_runs.result`. That gives reproducible historical reports ("Q2 audit as of 2026-07-01").
- **Performance:** scopes above 200k messages use rollups where possible. Otherwise the run is a background job with progress over SSE, and the UI shows partial results as they stream ("37% scanned").

## 5. Visual vocabulary (ECharts 6) and when to use each

| Data shape | Chart | Notes |
|---|---|---|
| Hierarchy (taxonomy) | **Sunburst** (≤ 3 levels visible), **Treemap** (many leaves, sizes matter) | Click a node to zoom in; the breadcrumb zooms out. Uses ECharts `universalTransition` between them |
| Flow across dimensions | **Sankey** (sender domain → category → outcome: answered/unanswered) | Hovering a band highlights its path |
| Time density | **Calendar heatmap** (one year per row), **timeline ribbon** (list scrubber) | Aggregated per day. Never over 366 cells per calendar |
| Composition over time | **Stacked area / streamgraph (themeRiver)** | top N + "other" |
| Ranking | **Horizontal bar** | Long labels stay readable. Sorted by default |
| Two dims × measure | **Heat table** (pivot with cell shading) | The accessible default. Every cell is clickable |
| Network | **Graph** (force) | Correspondents and orgs, top 150 |
| Distribution | **Box/violin, histogram** | Reply latency, sizes |
| Single figure | **KPI line** with a delta and an inline sparkline | Used sparingly. No hero-metric tiles |
| Proportion ≤ 5 parts | Donut | Over 5 parts falls back to a bar automatically |

Rules (from the dataviz and UX research): a legend sits next to each chart, the time grain can be switched, tooltips are keyboard-reachable, there's a table view for every chart (toggle `t`), a screen-reader summary sentence is generated per chart, and loading/empty/error states are designed. The categorical palette is a token set validated for colour-vision deficiency in both themes (12 §2). Category colours stay **stable** across all panels and pages (the colour belongs to the category, not to a series index).

## 6. Drill-down contract ("every number is a door")

Every mark emits a **predicate** built from the dimension values it represents:

```
click sunburst node "Apollo › Delivery delays"
→ predicate: cat:tx_812/apollo/delivery-delays
→ combined with report scope + report filters
→ opens split view: chart stays (dimmed context), message list on the right, filtered; breadcrumb:
  Vendor mail 2025 › Apollo › Delivery delays (43)
```

- **Deeper drill:** from any node you can:
  1. **zoom** to its children (if any),
  2. **split by** another dimension ("Delivery delays by sender domain"), which adds a temporary dimension,
  3. **sub-classify with AI** ("Break this down further"). It runs taxonomy discovery *only* on that node's messages and adds the result as level N+1 under the node. That is how the deepest categories get created on demand.
- **Synthesis per node:** "Summarize this category" runs 07 §6 on the node's messages, with citations.
- **Compare:** select two nodes or periods for a side-by-side with a diff ("+38% vs Q1").
- **Promote:** turn any node into a lens, a case, an export, or a filter on another report.
- **URL state:** report, drill path, split dims and selection all live in the URL and can be shared with the same user on another device.

## 7. AI report wizard (flagship flow)

```
1 Scope      "Which mail?"         query editor / pick lens / NL ("everything from our vendors last year")
2 Intent     "Organise it by…"     free text + presets: by project · by topic · by request type · by customer issue · by vendor and cost
3 Proposal   AI proposes a taxonomy tree with estimated sizes + 3 sample messages per node      (≈30–90 s, progress)
4 Refine     user edits tree: rename / merge / split / drag / delete / "add a category for X" / depth limit
5 Run        batch classification, after the user confirms an estimated count and time (G-20b) (progress per level, ETA, can leave the page; notification when done)
6 Review     low-confidence queue (optional, can be done later; report already usable)
7 Explore    auto-composed dashboard: sunburst + trend + top senders + figures synthesis; editable panels
```

- The generated taxonomy is a first-class `taxonomy(kind=report)`. It can be **reused** in other reports and promoted to a permanent user taxonomy, after which new mail keeps being classified into it.
- **Re-run with changes:** editing the taxonomy after the run reclassifies only the affected branches (diff-aware).
- **Narrative:** an optional AI "report notes" section (chat.smart) with headline findings, every claim cited to cells or messages.

## 8. Static report templates (no AI needed)

*Mail volume overview*, *Correspondent leaderboard*, *Response times*, *Attachment inventory*, *Newsletter burden* (volume vs open rate, with unsubscribe suggestions), *After-hours load*, *Security posture* (DMARC fails, external senders), *Mailbox growth and quota* (uses doveadm quota when the user is allowed).

## 9. Export and sharing

- Export a report as **PDF** (rendered print layout, charts as SVG, tables paginated, appendix of message lists per cell, optional), **CSV/XLSX** (one sheet per panel plus a membership sheet), or **JSON** (definition + results).
- Optional **scheduling** (phase 8+): run weekly and deliver into a lens or case as an in-app notification. Email delivery depends on SMTP, which is out of scope (G-30).
- **Reports are personal (G-28).** A report only ever covers the signed-in user's own mail. A report can be shared as its aggregate numbers, with no messages, subjects or names. There are no cross-user queries, and admins get no analytics over mail content.
