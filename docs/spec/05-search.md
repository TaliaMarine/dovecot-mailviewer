# 05 — Search, facets, lenses and deep category search

## 1. One query language everywhere

The search box, lenses, report scopes, MCP tool calls, export selections and AI-compiled questions all produce one **query AST**. Text is its canonical, human-editable form (Gmail-like, so people already know it):

```
from:alice@acme.com                 to: cc: bcc: participant:     (address, name, or domain: from:@acme.com)
subject:"budget review"             body:  attachment:  filename:*.pdf
in:INBOX  in:"Projects/Q4"  in:sent  in:any     (mailbox / special-use)
is:unread (app read state, G-03a) is:flagged is:answered is:thread-starter is:self-sent is:vip is:unanswered-by-me is:awaiting-reply
has:attachment has:pdf has:image has:calendar has:link has:amount has:note has:case has:tag
ext:pdf  mime:image/*  att:>3     (attachments by type and count; built, SHELF-2)
awaiting:1w  unanswered:1m         (minimum age of the follow-up radar, RADAR-2)
tag:Q4-Budget  tag:legal  -tag:done
cat:finance                         category subtree (includes all descendants)
cat:finance/invoices/disputed       exact deep path
cat:finance/**/disputed             any depth wildcard (lquery)
cat:finance/invoices>=0.8           confidence threshold
cat:?finance                        include *suggested* (unreviewed) classifications
taxonomy:"Vendor 2025 report" cat:projects/apollo/*
bundle:human  bundle:newsletter  bundle:receipt  bundle:notification  bundle:outreach  bundle:security
entity:org:"Acme NV"  entity:person:"Jan Peeters"  entity:iban:BE68*
amount:>1000  amount:500..2000EUR   currency:EUR
after:2025-03-01 before:2025-06-30  date:2025-Q2  date:last-spring  older:2y  newer:30d
size:>5MB   lang:nl   thread:<id>   case:"Audit 2025"   lens:"VIP + PDFs"
dkim:fail   list:newsletter@vendor.com
near:"invoice contractor"   semantic similarity clause (vector), combinable with any filter
like:<message-id>                   "more like this"
"exact phrase"  word*  -exclude  (a OR b)  a AND (b OR c)
```

Rules:
- Bare words are a full-text match across subject, from/to names, body and attachment names. If AI is enabled and the query is 3 words or longer, an implicit low-weight `near:` is added. The UI shows this as a removable chip.
- **Relative dates** (`last-spring`, `last-quarter`, `this-year`) resolve in the user's timezone and locale. The resolved range is always shown: "spring 2025 = 20 Mar – 20 Jun 2025".
- Parser: a hand-written Pratt parser in `internal/search/query`. It is round-trip safe (AST → text → AST is identity) and gives positioned errors for inline highlighting.
- Each AST is versioned (`v: 1`). Stored lenses migrate forward.

## 2. Execution planner (`internal/search/plan`)

```
AST → normalize (resolve dates, lenses, address aliases, category paths → category ids via ltree)
    → split: structured predicates | lexical terms | semantic clauses
    → cost-based choice:
        1. structured-only        → SQL on contents/locations/rollups (index-only where possible)
        2. lexical (+structured)  → FTS (tsvector GIN, or BM25 via pg_search) with filters pushed down
        3. semantic (+structured) → pgvector HNSW with iterative scan + filters (pre-filter by user partition)
        4. hybrid                 → run 2 and 3 in parallel, fuse with Reciprocal Rank Fusion (k=60),
                                    optional rerank of top 50 with llama.cpp /v1/rerank
    → group (none | thread | sender | category | day) → sort → page (keyset cursor, never OFFSET)
    → facets (parallel): counts per mailbox, bundle, top senders/domains, tags, categories (tree), entity kinds,
                         attachment types, year/month histogram — capped to top 20 each, from rollups when possible
```

- **Not cached yet:** if the user's index coverage is below 100% for the scope, the planner also runs IMAP SEARCH on the uncovered mailboxes and merges the results, flagged `partial`.
- **Keyset pagination:** `(sort_key, content_id)` cursors are opaque base64. The list can be virtual-scrolled to any depth. Jumping to a date ("scrub") gets a cursor through the `sent_at` index directly.
- **Timeouts:** 2 s budget for interactive queries. When it runs out, the response carries the best results so far and `incomplete: true`, and the UI offers "Keep searching".
- **Explain:** `?explain=1` (admin, or a user on their own queries) returns the plan, the SQL and timings, which shows up in the UI as "Why these results?"

## 3. Natural-language search ("Ask")

Typing a question (or pressing `?` in the search box) sends it to the LLM with a **JSON-schema-constrained** output (llama.cpp `json_schema` / GBNF), which yields a query AST plus a short interpretation:

```json
{
  "interpretation": "Invoices from a contractor, received around spring 2025",
  "query": "has:attachment (subject:invoice OR cat:finance/invoices OR near:\"invoice contractor\") date:2025-03..2025-06",
  "confidence": 0.72,
  "alternatives": ["...", "..."]
}
```

- The prompt gets the user's context *as data*: today's date, timezone, own addresses, top 200 correspondents/domains with countries, the names of taxonomies/tags/lenses, and the grammar of the query language with examples.
- The compiled query is shown as **editable chips** above the results ("Interpreted as: …"). People learn the language from it.
- **Self-repair:** if the compiled query returns 0 results, a second pass relaxes the constraints (drop the date, widen the category) and shows "No exact match. Showing results without the date constraint."
- **Question mode:** if the intent is a question ("when did we agree on the price?") and not a search, results are retrieved (hybrid, top 20 chunks), then answered with citations through the synthesis pipeline (07-ai §6).

## 4. Lexical engine choice

| Option | Pros | Cons |
|---|---|---|
| Postgres built-in FTS (`tsvector`, `ts_rank_cd`) | No extension. Mature. Per-language configs with `unaccent`. | Ranking is weak on long docs. No BM25. Multi-language mailboxes need per-row config. |
| ParadeDB `pg_search` (BM25, Tantivy) | Real BM25, fast faceting, fuzzy, phrase | Extension availability and packaging. Dependency risk. |
| Dovecot FTS (flatcurve/solr) via IMAP SEARCH | Server-side, no duplication | No ranking, no facets, per-mailbox, slow for UI |

**Decision (default):** built-in FTS behind a `LexicalIndex` interface, with `pg_search` as an optional backend chosen at deploy time. IMAP SEARCH is used only for the uncovered fallback. Language: English only. Full-text uses the `english` regconfig, and the `simple` vector covers non-English tokens. Every row also gets a `simple` + `unaccent` vector, so exact tokens (IDs, invoice numbers) always match. Trigram is used for fuzzy matching of addresses and subjects. See G-15.

## 5. Facets in the UI (and why they're fast)

- **Facet rail:** collapsible groups (Mailbox, Bundle, Category tree, Tags, People, Organisations, Amounts, Attachment type, Year → Month). Each value shows a count and a micro-bar. Click to add a filter, alt-click to exclude, shift-click to multi-select OR.
- Facets compute **with the current filter minus the facet's own filter** (disjunctive faceting), so options don't vanish after the first click.
- The category facet is a **tree with counts per node** (aggregated over subtrees through ltree `path <@ x`). The user can drill to any depth, and the deepest non-empty path shows "(leaf)".

## 6. Lenses (live virtual folders)

- A lens is a saved query plus presentation (sort, grouping, density, columns) and an icon/colour.
- The sidebar shows a live count, "new since last view" and a 12-week sparkline. Counts refresh through SSE when sync touches matching rows. Matching is incremental: new contents are evaluated against all of the user's lenses with a compiled predicate in Go, no SQL per lens per message.
- **Lens templates** ship out of the box (editable): *Needs reply*, *Waiting on others*, *VIPs*, *Attachments this month*, *Receipts*, *Large mail*, *Security alerts*, *Newsletters I never open*.
- **Nested lenses:** `lens:"VIP" has:pdf`. A cycle in lens references is detected and reported.
- **Lens diff:** "12 new since Tuesday · 3 left the lens" (e.g. replied, re-categorized).

## 7. Search UX details

- Instant results as you type (debounced 150 ms, results streamed). Recent and pinned searches. Autocomplete for operators, addresses, tags, categories and entity values with counts.
- **Query chips:** each clause is a chip that can be toggled, negated, edited or dragged into a lens, with a keyboard path for each action.
- **Highlighting:** server returns `ts_headline`/BM25 snippets with offsets. Semantic hits show the best-matching chunk ("matched on: '…payment for the Ghent renovation…'").
- **Result grouping toggle:** messages / threads / senders / categories.
- Results can be turned into: lens, case, report scope, export, MCP-shareable query link.

## 8. Search quality gate (P-2, P-2a)

Speed alone didn't decide the pre-mortem. The likeliest reason for abandoning the app is that search didn't find things. So search quality is a measured gate, and P3 doesn't start until it passes:

- **Question set:** the user writes 30 to 50 real questions from their own archive, such as "the Ghent invoice from March" or "what did the supplier agree on delivery dates". Each one has its expected message(s), recorded by stable key. The set lives in `testdata/eval/search/` and is never sent anywhere.
- **Pass bar (P-2a):** the wanted message is in the top 10 results, within 3 seconds, for at least 90% of the questions.
- **Measured each time:** recall@10, time to first useful result, and the share of questions that needed a filter the user had to guess.
- **Reruns:** on every planner or ranking change, and again at P5 when embeddings join the hybrid ranking. A regression blocks the merge.
- **Latency targets** from §2 stay as they are. They're secondary to the quality bar.

## 9. Ignored content in the query language

- Ignored content is excluded from every query by default, through the planner (06 §8).
- `is:ignored` or `in:ignored` returns only ignored content, for the Ignored view. `ignored:rule:<name>` filters by the rule that hid it. `is:rehabilitated` shows items restored from a rule.
- Any query can ask for hidden items explicitly (`include:ignored` in the query, or the "include hidden" toggle), but only with a visible banner: "Including 47 hidden messages".
- Lenses, reports and MCP tokens never include ignored items unless the lens or scope says `include:ignored` and the token grants the `mail:ignored` scope (new, not granted by default).
