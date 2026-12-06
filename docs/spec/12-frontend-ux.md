# 12 — Frontend and UX (Vue 3.5 + Vuetify 4)

## 1. Design direction

**Subject:** a sorting room for a lifetime of mail. Its audience is power users with huge archives and its main job is **finding**. In impeccable's terms this is an *Operate* surface: scanability, consistency and native expectations beat expression. The brand lives in precise details, not decoration. ui-ux-pro-max's email-client row says the same: flat, Swiss-leaning, 150 ms transitions, no shadows.

**The memorable element (boldness is spent in one place):** the **Timeline scrubber**, a slim vertical density ribbon down the right edge of every message list. It shows mail volume per day or week for the current query, coloured by bundle or category, with year ticks. Hover shows "March 2025 · 412 messages", and dragging jumps the virtual list to that date. It shows at a glance where a query's mail clusters in time, and it turns scrolling through 200k results into one gesture. Everything else stays quiet.

### 1.1 Token plan

**Colour.** OKLCH ramps are generated from these anchors. Light and dark are designed separately, not inverted.

| Token | Light | Dark | Role |
|---|---|---|---|
| `paper` | `#F3F5F7` | `#14181F` | app background (cool grey, deliberately *not* cream) |
| `frame` | `#E6EAEE` | `#1C222B` | second neutral: rails, facet panel, list header, so it isn't "grey with one accent" |
| `ink` | `#1E2632` | `#E4E8EE` | text. A slate ink chosen to sit with the blue; secondary text is a tint of it, never plain grey |
| `registered` | `#2449B8` | `#86A2FF` | the one accent: primary actions, selection, focus ring, links |
| `franked` | `#BE2F2A` | `#FF7A6E` | unread marker, destructive actions, errors. Never decorative |
| `pending` | `#9E6210` | `#E7AB4E` | *awaiting human decision*: AI suggestions, staged bulk actions, partial-index notices |

- The light `pending` anchor was `#A86A12` in draft v0.2. It measured 4.06:1 on `paper` and 4.43:1 under white text, so the contrast test (`web/src/theme/tokens.test.ts`) failed it. It is now `#9E6210` (4.57:1 and 4.99:1).
- AI content is **not purple**, since purple-to-blue is the generated-UI tell. AI output is marked by *state* instead: `pending` amber plus a dashed outline while unreviewed, and plain ink once accepted. The visual language says "needs your decision", not "magic".
- The **categorical palette** for charts and category colours is a separate 10-hue set, validated for colour-vision deficiency and 3:1 against `paper` in both themes (`web/src/theme/categorical.ts` with a test that computes contrast/ΔE). A category keeps its hue everywhere.
- Contrast: 4.5:1 for text, 3:1 for UI and icons, checked per theme in a unit test over all token pairs that are actually used together.

**Type.** One family: **Atkinson Hyperlegible Next** (variable, 200–800). Its glyphs disambiguate `l I 1 | 0 O`, which matters in an app full of invoice numbers, IBANs, addresses and message IDs, and it stays legible at 13 px in dense lists. **Atkinson Hyperlegible Mono** is used only where text *is* code: the query editor, raw source and headers view.

Fixed rem scale, ratio ≈ 1.2: `12 / 13 / 14 (UI base) / 16 (reading) / 19 / 23 / 28`. Rules:
- tabular figures (`font-variant-numeric: tabular-nums`) for counts, dates, sizes and amounts;
- prose (briefings, plain-text mail) at 66ch and line-height 1.55;
- `text-wrap: balance` on headings and `pretty` on prose;
- sentence case everywhere, with no all-caps labels.

**Shape and depth.** There are no shadows on surfaces: hierarchy comes from the two neutrals plus 1 px `ink @ 12%` hairlines. Radius follows hierarchy, so it isn't uniform:
- 2 px for selection bars and inline marks;
- 6 px for controls and chips;
- 10 px for floating surfaces (menus, command palette, dialogs). These are the only elements with elevation: MD3 level 2, tinted, no grey blur.

**Spacing.** A 4 px base: `4 8 12 16 24 32`. Comfortable density uses 40 px list rows (two lines) and compact uses 28 px (one line).

**Motion.**
- Durations: 150 ms for entrances and 100 ms for exits, eased `cubic-bezier(0.16,1,0.3,1)`. No page-load choreography.
- Motion only answers actions: a pane opens, a tag lands, a bulk action is staged.
- Hover never moves anything.
- Under `prefers-reduced-motion`, cross-fades replace slides, so feedback is kept.

**Icons.** One set: `@mdi/js` (Material Design Icons, tree-shaken SVG paths, Vuetify's native `mdi-svg` icon set), outline variants by default and filled variants only for the selected/on state. No emoji as icons. The wireframes use glyphs only as placeholders.

### 1.2 Review against the defaults (what changed and why)
- *First idea:* postage-stamp shapes (perforated edges) for tags and "postmark" circles for dates. **Cut.** It reads as costume, and the perforated outline costs density. The postal vernacular survives in **naming** ("registered", "franked", "sorting"), in the **security-envelope tint pattern**, and in the scrubber.
- The security-envelope pattern is the fine blue crosshatch printed inside real envelopes. It appears in exactly two places: empty states and the PDF cover page. Elsewhere there's none.
- *First idea:* a dark navy sidebar with a bright accent. **Changed** to the two-neutral system above, because the dark rail plus one accent is the generic dashboard default.
- *First idea:* KPI tiles on the analysis home. **Changed** to a single sentence-style summary line with inline sparklines ("4,812 messages this quarter, 18% fewer than last; most from Acme NV"). No hero-metric tiles.

## 2. Vuetify 4 setup

- Two custom themes, `sortingLight` and `sortingDark`, generated from the tokens above. Following the OS is handled by our own `useThemeMode` (system, light, dark), not by Vuetify's `system` mode: that mode only resolves to themes literally named `light` and `dark` (checked in Vuetify 4.3.6). The CSS variables are keyed on `<html data-theme>`.
- **CSS layers:** our tokens and overrides live in unlayered app CSS (which beats Vuetify's layers by design), and component-level tweaks go through the global `defaults` config, not `!important`.
- Global defaults: `VBtn { variant: 'text', rounded: 'md' }`, `VCard { flat: true, border: true }`, `VList { density: 'compact' }`, `VChip { variant: 'tonal', size: 'small' }`, and `elevation: 0` except overlays.
- Breakpoints follow Vuetify 4 (md 840, lg 1145, xl 1545). Layout changes are structural (§3.4), not just reflow.
- The browser defaults are themed too: `::selection`, `caret-color`, scrollbars (`scrollbar-color`), the focus ring (2 px `registered` + 2 px offset), and `accent-color`.
- **Labs components** (`VCommandPalette`, `VHeatmap`) are always wrapped in our own components (`FrkCommandPalette`) so a labs API change touches one file.

## 3. Layouts

### 3.1 Main: sorting frame (≥ lg)

```
┌──────────────────────────────────────────────────────────────────────────────────────────────┐
│ ▣  [ from:@acme.be  has:pdf  date:2025  ⌄  · Ask anything… ]          ⌘K   ◐   avatar      │ query bar = chips + free text
├────────────┬───────────────────────────────────────────┬─┬────────────────────────────────────┤
│ Lenses     │ 1,284 results · grouped by thread   ⇅ ≡   │▒│ Re: Ghent renovation – invoice 3   │
│ ● Needs re │ ┌───────────────────────────────────────┐ │▒│ Jan Peeters → you · 14 Mar 2025    │
│ ● VIPs  12 │ │● Jan Peeters        Invoice 3 – Ghent │ │█│ ┌ Briefing ───────────────────────┐ │
│ ● Receipts │ │  Final amount €12,480 incl. VAT… 14:02│ │▓│ │ • Final invoice agreed €12,480  │ │
│ Bundles    │ │  Acme NV            Delivery update   │ │▒│ │ • Open: payment date (m9)       │ │
│  Human     │ │  …                                     │ │░│ │ • File: invoice_3.pdf (m5)      │ │
│  Newslet.  │ │                                        │ │ │ └─────────────────────────────────┘ │
│ Categories │ │                                        │ │▒│ [message body in sandboxed iframe]  │
│ ▸ finance  │ │                                        │ │▓│                                    │
│ ▸ projects │ │                                        │ │ │ 📎 invoice_3.pdf  212 KB           │
│ Mailboxes  │ └───────────────────────────────────────┘ │'24│ tags: Q4-Budget ✕  + · case: Audit  │
│ Cases      │ [facet rail toggle ⌥F]                    │ │                                    │
└────────────┴───────────────────────────────────────────┴─┴────────────────────────────────────┘
  sidebar 248px     list (min 420px)              scrubber 14px     reader (flex, min 480px)
```

- The scrubber ribbon is drawn 14 px wide inside a 24 px hit area, which meets the WCAG 2.2 target-size criterion (2.5.8). axe flagged the bare 14 px version.
- All panes are resizable with the keyboard as well (`⌥←/→` when a divider has focus). Widths are persisted.
- The **facet rail** slides in between the sidebar and the list (`⌥F`). It's open by default when the query has filters.
- **Layouts:** *Side preview* (default), *Bottom preview*, *No preview (list only + full reader)*, *Reading mode* (`⇧Enter`, a centred 72ch column with the thread on the left as a minimap). This follows SnappyMail's three layouts plus one.

### 3.2 Analysis workspace

```
┌ Reports ▸ Vendor mail 2025 ▸ Apollo ▸ Delivery delays (43) ─────────────── [Live ●] [Export ⌄]┐
│ Scope: bundle:human from:@*.be after:2025-01-01 · 3,912 messages · taxonomy "Vendors 2025"   │
├──────────────────────────────────────────┬────────────────────────────────────────────────────┤
│        sunburst (drillable)              │ Messages in "Delivery delays"    sort ⌄  [Make lens]│
│                                          │ ● Acme NV   Shipment week 12 slips…    12 Mar      │
│   ───────────────────────────────        │ ● Acme NV   Revised schedule            19 Mar      │
│   stacked area by month (series = L1)    │ …                                                  │
│   ───────────────────────────────        │ [Summarize this category]  [Break down further ✦]  │
│   heat table: L2 × month (clickable)     │                                                    │
└──────────────────────────────────────────┴────────────────────────────────────────────────────┘
```

Charts stay as context (dimmed except for the selected path) while the right side shows the members of whatever was clicked. `Esc` walks the breadcrumb back up one level.

### 3.3 Review queue

This is a full-width list grouped by suggested category, with a confidence bar per row and `y`/`n`/`e` (edit category). A sticky footer reads "Approve 45 above 85% confidence · Undo available for 30 s".

### 3.4 Smaller screens

- **md:** sidebar collapses to an icon rail, the reader becomes an overlay sheet, and the scrubber stays.
- **< md:** a single column with a stacked navigation (list ↔ reader), the query bar on top, a bottom bar (Lenses · Search · Reports · Me), and the scrubber as a horizontal ribbon under the query bar. Touch targets are ≥ 44 px. Reading and search are first-class on a phone. Report editing is desktop-first, but report viewing works on mobile.

## 4. Key components (`web/src/components/pm/`)

| Component | Notes |
|---|---|
| `FrkQueryBar` | Tokenizes our query language into chips (toggle, negate, edit, drag to the sidebar to make a lens). Autocomplete with counts. NL mode shows "Interpreted as…". IME-safe Enter (`isComposing`). Mono font inside chips |
| `FrkMessageList` | Custom virtual list (fixed row heights per density), keyset infinite query, `shallowRef` rows, `v-memo` per row, range selection (shift), sticky day/thread group headers, rows announce "unread, from Jan Peeters, Invoice 3, 14 March". `VDataTableVirtual` provides the *table mode* (columns) |
| `FrkScrubber` | Canvas density ribbon from the `/histogram` endpoint (≤ 600 buckets). Keyboard: focus, then ↑/↓ move a month, PgUp/PgDn a year, Enter jumps. `aria-valuetext` "March 2025, 412 messages" |
| `FrkFacetRail` | Disjunctive facets, category tree via `VTreeview` with counts and lazy children, include/exclude/OR interactions with keyboard equivalents |
| `FrkReader` | Sandboxed iframe (§5), header block, briefing card, attachments, tags/cases/notes, entity highlights toggle, "show quoted" collapse, raw/headers views |
| `FrkBriefingCard` | Streams tokens. Cited bullets link to messages. "Regenerate" and "Copy". Says "Generated by {model} · local" |
| `FrkCommandPalette` | §6 |
| `FrkStagingTray` | §7 |
| `FrkChart` | Wraps `vue-echarts` with the drill contract (mark → predicate), a table toggle, an SR summary, loading/empty/error states, theme tokens, and the category colour map |
| `FrkCategoryTree` | Editor for taxonomies (drag to move, keyboard move with `⌥↑/↓`, merge, split), with size estimates |

## 5. Rendering email safely

1. The server sanitizes with bluemonday (04 §5) and rewrites `cid:` links to authenticated attachment URLs and remote URLs to proxy placeholders.
2. The client renders into `<iframe sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox" srcdoc>`. That means **never `allow-scripts`**. The dangerous combination is `allow-scripts` together with `allow-same-origin`. Same-origin without scripts lets the parent measure and style the document while nothing inside it can execute. The `srcdoc` also carries its own CSP meta, `default-src 'none'; script-src 'none'; img-src data: <app>/api/v1/proxy/ <app>/api/v1/att/; style-src 'unsafe-inline'; font-src data:`, and a CI test asserts that no code path ever adds `allow-scripts`.
3. A DOMPurify pass on the client adds defence in depth against server sanitizer bugs.
4. Links open with `rel=noopener noreferrer` via the parent: a click is intercepted, and the URL is shown in a hover chip with the **real destination** and a lookalike-domain warning.
5. Auto-height: the parent observes `iframe.contentDocument.documentElement` with `ResizeObserver` (possible because of same-origin), so the reader scrolls as one surface with no nested scrollbars. Very wide newsletter layouts are scaled to fit with a "View at original size" toggle.
6. Dark mode for email bodies is opt-in per user. It uses a smart color-inversion stylesheet injected into the iframe and is never applied to images.

## 6. Keyboard and command palette

**Palette** (`⌘K` / `Ctrl K`) searches commands, lenses, tags, categories, people, reports and settings with fuzzy matching. It can chain actions (`select from:sender › tag "2026 Taxes" › archive`) through a mini-grammar with previews of the affected count before running. Recent and frequent commands come first. Every palette entry shows its shortcut so people learn them.

**Shortcuts** (Gmail/SnappyMail-compatible where possible; `?` shows the sheet; all rebindable; never override AT or system keys):

| Keys | Action |
|---|---|
| `j / k`, `↓ / ↑` | next / previous message |
| `n / p` | next / previous in thread (reader) |
| `o`, `Enter` / `u`, `Esc` | open / back to list |
| `/` | focus search · `?` in search: ask mode |
| `x`, `⇧x` range, `*a` all, `*n` none | select |
| `l` | tag picker · `c` case picker |
| `m` | toggle read or unread, in this app only (G-03a) |
| `g i / g l / g r / g c` | go to inbox / lenses / reports / cases |
| `b` | toggle briefing · `t` toggle chart↔table · `.` more actions |
| `z` | undo last action |
| `⇧Enter` | reading mode |
| `[` / `]` | collapse sidebar / reader |
| `⌥F` | facet rail |
| `y / n` | approve / reject (review queue) |

## 7. Bulk velocity, done safely

- A selection can be any size, including "all 18,204 results of this query": it's sent as a **query**, not as IDs.
- Bulk actions (tags, cases, classifications) first go into the **staging tray**. A docked panel shows: "Tag 18,204 messages '2026 Taxes'. Preview: 5 samples, by mailbox: INBOX 12,001 · Archive 6,203. [Apply] [Discard]".
- Applying runs as a job with progress. App-side actions are undoable for 24 h (the batch is recorded as an inverse operation).
- Actions over 1,000 messages need an explicit confirm that names the count ("Apply to 18,204 messages"). There is no "Are you sure?" copy.

## 8. States and copy

- **Loading:** skeleton rows that match real row geometry. Spinners only for actions under 1 s.
- **Index building:** an inline `pending` notice in the list header, "Search covers 62% of your mail so far. Older messages are still indexing.", with a progress ring and an ETA.
- **Empty search:** "No messages match all of these filters. Remove 'date:2025' to see 37 results." The relaxed query is suggested with its count, computed through the planner.
- **Errors:** name what failed and the fix. "Can't reach the mail server. Retrying in 10 s. [Retry now]". No apologies.
- **AI unavailable:** AI affordances are hidden and a single status chip says "AI offline". Search keeps working.
- **Voice:** plain verbs, sentence case, consistent action names (the "Approve" button produces the toast "Approved 45 classifications").

## 9. Frontend architecture

- `web/` uses Vite 8, Vue 3.5, Vuetify 4 (with `vite-plugin-vuetify` auto-import plus tree-shaking), **TypeScript ^6 (pinned below 7)**, `vue-tsc`, ESLint flat config, and Prettier.
- Routing: `vue-router` with lazy routes (`/m/:lens?`, `/t/:thread`, `/r/:report/:drill*`, `/cases/:id`, `/settings/*`, `/admin/*`). All view state (query, selection anchor, pane layout, drill path) is serialized into the URL. Back/forward restores scroll position and filters.
- Server state uses TanStack Vue Query (keyset `useInfiniteQuery`, optimistic mutations for tags, SSE events → `queryClient.invalidateQueries` / `setQueryData` patches). UI state lives in Pinia.
- Realtime: `useEventSource('/api/v1/events')` with Last-Event-ID resume and a heartbeat.
- i18n: vue-i18n with ICU messages, plus `Intl` for dates, numbers and currencies (amounts shown in the original currency with an optional conversion hint).
- Performance budgets: initial JS < 250 KB gz (ECharts is lazy-loaded with the analysis routes and registers only the charts it uses), first interaction < 1 s on the reference laptop, list scroll at 60 fps with 100k rows, input latency < 100 ms.
- Online only (G-38). No offline cache, and no service worker for data. When the server is unreachable the UI says so plainly and keeps the last rendered view on screen.

## 10. UX quality gates (each phase's exit criteria include these)

- [ ] Every interactive component has default, hover, focus, active, disabled, loading, error and success states.
- [ ] Skeletons for loading. Empty states teach the next action. Errors name the problem and offer recovery.
- [ ] Every action is keyboard-reachable. Tab order matches visual order. Focus is visible at 3:1. Sticky UI never hides focus (WCAG 2.2). Dialogs and the palette trap and restore focus. Drag has a keyboard alternative.
- [ ] Contrast is 4.5:1 for text and 3:1 for UI, per theme. Colour is never the only signal (unread = weight + dot, AI = dashed + label).
- [ ] Tokens only: no raw hex in components (lint rule). One icon family.
- [ ] Lists over 50 items are virtualized. No layout shift. 60 fps scroll at 100k rows.
- [ ] Charts have a legend near the chart, keyboard tooltips, a table alternative, an SR summary, empty/loading/error states, and export.
- [ ] Stress data: 10k+ messages, subjects and names over 100 chars, emoji/RTL/CJK, slow network, 401/403/404/409/429/500.
- [ ] Slop scan clean: `npx impeccable detect web/src` and the live URL. `/impeccable audit` ≥ 18/20 with no P0/P1. `/impeccable critique` with the "impatient power user" persona. Finish with `harden` → `polish`.
- [ ] axe-core run in Playwright on every route, with zero serious or critical violations.
