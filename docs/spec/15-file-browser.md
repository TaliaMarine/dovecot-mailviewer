# 15 — File browser: a virtual file system over attachments

> Status: design, four owner answers recorded (2027-01-01). Nothing here is built. Decision ids FB-1 to FB-22 are proposals until they are copied into 31-decisions.md. Where this chapter contradicts an existing decision it says so (section 13).

## Answers of 2027-01-01

The owner answered four questions on this chapter. They override the text below where it differs.

| Question | Answer | What changes below |
|---|---|---|
| Slice 1 inside v1, right after P4? | **Yes.** The v1 cut line of G-44 moves to include slice 1. | 20 gets P4b inside v1 (FB-A1). |
| Agent labels always `proposed`? | **No: applied at once** (G-35 as written). Provenance (who, model, confidence, rationale, batch) is still recorded on every label, and a batch of agent labels is undone as one action. A per-token "propose only" mode stays possible later; it is not built first. | FB-5 and FB-6: `status` defaults to `accepted` for every writer; the `~pending` directory shows only labels that a token or rule created in "propose only" mode, so it is empty at first (FB-A2). |
| pdf.js in an opaque-origin `allow-scripts` frame? | **Yes.** MAIL-7's test becomes two constants with two invariants, and the CSP and frame headers are narrowed for that one route. | As designed (FB-A3). |
| Tag names 128 / 40 per segment / depth 6? | **Yes.** TAG-1's 64 characters becomes 128 in total. | As designed (FB-A4). |

## 1. Goal, non-goals, fit in the phases

### 1.1 Goal

A screen that shows the user's attachments as a **virtual file system**, so that mail becomes something you can browse like a drive. The same query language, facets, lenses and Ignore choke point that drive search decide what is in the tree. The hierarchy comes from one of several **roots**: labels (including hierarchical labels such as `Clients/Acme/Invoices`), people and organisations, mail folders, dates, file types, or one flat list.

The reason it exists is the agent loop. An AI (the app's own in P5/P6, or an external agent through MCP in P4) reads attachments, proposes hierarchical labels and applies them in bulk. The user then walks the result as folders, previews files **in place**, and jumps to the source message whenever the file alone is not enough. Without this screen the output of that loop is a flat tag list in the sidebar.

### 1.2 Non-goals

- Not a second mail store and not a copy of files. Every file shown is a view over an attachment that the mail server holds (03 §3, 00 §4 principle 8).
- No write to IMAP, ever (G-03). Labels live in the app.
- No upload, no editing, no renaming of the file itself, no sharing link (P-5, G-28).
- No full document editor and no faithful Office rendering in the first slices (section 6).
- No new taxonomy system. Labels are the existing tags (FB-1).
- No cross-user anything (02 §8).

### 1.3 Placement

| Question | Proposal |
|---|---|
| Phase | New phase **P4b — File browser**, after P4 (MCP). It is built after the MCP endpoint on purpose: an agent must be able to create labels before the user has anything to look at. |
| v1 cut line (G-44) | **Slice 1 (section 15) goes inside v1; slices 2 to 5 are later.** Reason: without slice 1, the MCP write path (`organize:write`) has no review surface, and reviewing by `tag:` searches in the mail list is the weak point of the whole agent story. Slice 1 is small because it reuses tags, bulk, the query bar, the reader and the download endpoint. This moves the v1 line from "P4" to "P4 + P4b slice 1". It is a decision for the user (open question 1). |
| Size | Slice 0 (data prerequisites) S. Slice 1 M. Slices 2 to 5 together M to L. Whole feature **L** (5 to 8 weeks full-time, 2 to 3 times that part-time, G-44). |
| Supersedes | 06 §7 "Attachment shelf". The shelf (P3, not built) becomes slice 1 of this chapter, so it is not built twice. 20 P3 should drop "attachment shelf" from its list. |

## 2. What exists today (design against reality)

Facts read from the code on 2027-01-01. The design depends on each of them.

| Fact | Where | Consequence |
|---|---|---|
| Attachments are rows `attachments(content_id, idx, filename, mime, size_bytes, text_note)`. No hash, no sniffed type, no dimensions. | migration 00008 | Dedup by hash (06 §7) and file identity need new columns and a backfill. |
| Only **non-inline** attachments are recorded (ATT-1, ATT-6). | extract, text pass | The browser lists exactly what the reader lists. Inline pictures never appear. |
| Attachment text is **one concatenated column** `contents.attachment_text` (256 KB per message), feeding the search vectors. | 00008, 00010 | "Show extracted text" per file needs per-file text (new table, section 9). |
| Attachment bytes are **not stored**. `Attachment()` fetches the whole message with `BODY.PEEK` and cuts the part out. | `internal/mailbox/service.go` | Every preview is an IMAP fetch unless cached. A cache is part of the design (section 6.4). The G-13 raw cache is not built either. |
| Downloads are always `attachment`, `nosniff`, `CSP: sandbox; default-src 'none'`, and HTML, SVG and XML become `application/octet-stream`. | `hardenDownload`, `downloadType` | Inline preview needs a second, deliberately narrow path. It does not weaken the download path. |
| The worker image has `pdftotext`, `pdftoppm` and `tesseract`. The web image is distroless and has none of them (DEPLOY-1). | deploy docs | Anything that runs a native tool runs in the worker. The web pod only serves bytes and stored renditions. |
| Tags: `tags(id, name, color)`, unique on `lower(name)`. `content_tags(content_id, tag_id, stable_key, source, created_at)` with `source in (user, rule, ai, mcp, imap)`. Name is 1 to 64 characters, a slash nests for display. `tag:Clients/*` matches the branch. | 00012, `search/tags.go` | Hierarchy already exists in names. Provenance is only `source` and `created_at`: no actor, no confidence, no review state. |
| Bulk actions are `tag.add` and `tag.remove` on a message selection, staged, applied, undone for 24 h. `bulk_changes` is keyed by `content_id`. | 00012, `search/bulk.go` | File-level labels need a sibling table, not a change to this one. |
| Query language has `has:attachment\|pdf\|image\|docx\|xlsx`, `filename:` (glob), `size:` (message size), `tag:`, `note:`. `attachment:` is refused as "not built". | `search/plan.go` | Only additions are proposed (section 10.4). |
| Message ids: search hits carry the index id and an opaque `msg_…` id. Attachments are addressed `/messages/{id}/attachments/{index}`. | `api/search.go`, `api/mail.go` | A stable file id is needed (FB-4). |
| Frontend: `LiveMailView` with `FrkResizer` panes, `LiveSearchBox`, `LiveQueryChips`, `LiveReader` (frame from `mail/frame.ts`), `LiveTagDialog`, `useTags` (staged bulk), tokens in `theme/tokens.ts`, ten tag hues by slot. Routes `/m/:lens?`. | `web/src` | The new view is a sibling route reusing those parts. |
| App CSP: `default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'`. Every response has `X-Frame-Options: DENY`. | `internal/webui`, OPS-3 | No `frame-src`, `media-src` or `worker-src`. Section 13 lists the changes. |

## 3. Labels, tags and categories: one system, one word

### 3.1 Labels are tags (FB-1)

"Label" in this chapter means the existing **tag** (06 §1, TAG-1 to TAG-7). There is no second label table. The hierarchy is the slash in the name, which the search language already understands (`tag:Clients/*`).

What changes is additive:

1. Hierarchy becomes first class for **browsing**. Ancestors are **implicit**: `Clients` and `Clients/Acme` exist as directories when any tag at or below them has files. A tag row is not required for each ancestor, and a tag may also exist at an ancestor name (files labelled `Clients` directly sit in the `Clients` directory).
2. Tags gain **provenance and a review state** (section 8.2).
3. Tags can also be applied to **one attachment** inside a message, not only to the message (FB-3).
4. Name rules get stricter and deeper (section 8.6; this touches TAG-1).

### 3.2 Word choice

Keep `tag` in the API, the database, the query language and MCP tool names (`tag_messages` is already in 10 §5). Accept `label:` as a parser alias of `tag:`, because agents and people will type either. In the UI, the sidebar keeps "Tags". The browser's root is called **Tags** as well. Whether user-visible copy should say "label" everywhere is open question 2: it is a copy-only change later, not a schema change.

### 3.3 Relationship to categories (P6, ltree)

| | Tags (this chapter) | Categories (`cat:`, 05 §1, 07 §7, P6) |
|---|---|---|
| Who defines the structure | The user, or an agent, by writing paths | AI proposes a taxonomy, the user edits it, classification runs per report scope (G-20b) |
| Unit | Message, or one attachment of a message | Message |
| Path syntax | Free-form names with `/` | `ltree` (`finance.invoices.disputed`), labels restricted to `[A-Za-z0-9_]` |
| Review | `proposed` then `accepted` (this chapter) | `suggested` then `accepted` (03 classifications) |
| Confidence, rationale | Optional fields on the label link | Required fields |
| Search | `tag:` | `cat:` |

The rule (FB-2): **tags are the filing layer the user and agents write; categories are the AI's modelled taxonomy for reports.** They do not merge, and nothing converts silently.

- The browser gets a second path provider, **By category**, in P6. It uses the same directory-listing contract (section 10), with `cat:` and ltree `<@` behind it. It is read-only except for review.
- A one-way bridge is offered in P6, never automatic: "Copy this category branch to tags" writes tags with the category path as the name and `source='ai'`, `status='accepted'`. This is the same spirit as the folder seed (G-19).
- P6's review queue and this chapter's pending-review view share one component and one set of keys (`y`, `n`), with two data sources. They do not share a table.

ltree is not used for tags on purpose. Tag names allow spaces, accents and any script, and are unique without regard to case. An ltree label cannot hold them without a slug mapping that would be a second source of truth.

## 4. The virtual file system model

### 4.1 Vocabulary

| Term | Meaning |
|---|---|
| **Instance** | One attachment of one message: `(content_id, file_id)`. Many instances can be the same file. |
| **File** | The bytes, identified by `file_id` = SHA-256 of the decoded attachment bytes. A **leaf** in the browser is one file. |
| **Directory** | A virtual node in a root's hierarchy. It has a path, child directories and leaves. It has no row of its own (ancestors are implicit). |
| **Root** | The provider that decides how paths are built. |
| **Scope** | The query (and lens) that decides which messages, and which instances, are visible. |

### 4.2 Roots

| Root | Path looks like | Built from | Notes |
|---|---|---|---|
| **Tags** (`label`) | `Clients/Acme/Invoices` | `tags.name` split on `/`, for message tags and attachment tags | Pseudo directories: `~unlabelled`, `~pending` (section 4.5). The root that matters most. |
| **People** (`person`) | `acme.be/jan.peeters@acme.be` | `contents.from_domain` then `from_addr` | Organisation (domain) then person. Display name shown, address in the path. Slice 1 uses the sender. Counterparty logic for sent mail waits for `addresses.is_self` (03 §4, P3 correspondents) and is then added without changing the path scheme. |
| **Folder** (`folder`) | `Projects/Q4` | `mailboxes.name` split on its delimiter, through `message_locations` | A message in two folders puts its files in both. Excluded and gone folders are hidden (same rule as search). |
| **Date** (`date`) | `2025/03` | `contents.received_at` (arrival, as QL-4) | Year, then month. |
| **Type** (`type`) | `Documents/PDF` | sniffed `kind` then extension | Groups: Documents, Spreadsheets, Presentations, Images, Audio and video, Archives, Calendar and contacts, Email, Text and code, Other. |
| **All files** (`all`) | (no path) | every instance in scope | A flat, sortable list. The default landing root when no tags exist yet. |
| **Category** (`category`) | `finance/invoices` | `cat:` and ltree | P6. Read-only structure. |
| **Case** (`case`) | `Audit 2025` | `case_items` | When cases exist (P3). One level. |

A root is a small interface, so adding one is a provider and not a screen:

```
type PathProvider interface {
    Children(ctx, scope Scope, path []string, page Page) (Listing, error) // directories with counts + leaves
    Predicate(path []string) query.Node                                    // the path as a query, to count, select, export
}
```

`Predicate` is the key design choice. Every directory is also a query: `label` gives `tag:Clients/Acme/*`, `folder` gives `in:"Projects/Q4"`, `person` gives `from:@acme.be`, `date` gives `date:2025-03`, `type` gives `kind:image`. So **selecting a directory for bulk or export is selecting a query**, which reuses the selection object of 13 (query-based, re-evaluated at apply, with drift).

### 4.3 One file under many paths, never copied

A file appears in every directory its instances qualify for. Nothing is duplicated: the tree is a query result, the leaf id is the same everywhere, and opening it from any path opens the same file. Consequences the UI must make visible, not hide:

- Counts at a parent are **distinct files** under it, never the sum of its children (a file under two children counts once at the parent).
- The details pane lists "Also in" directories for the current root.
- "Remove from this directory" is not "delete". In the Tags root it removes this one label from the file's instances. In other roots it does not exist (you cannot un-sender a file).

### 4.4 Hash dedup and filename collisions

- Two instances with the same `file_id` are **one leaf** in a directory, with `copies` = instances in scope and `messages` = distinct messages. "This PDF was sent 7 times in 4 threads" (06 §7) is a column.
- Display name = the most common filename among the instances in scope (newest wins a tie). Other names appear in the details pane as "Also named".
- Two **different** files with the same display name in one directory are both shown. The later ones get a muted suffix with the date: `invoice.pdf`, `invoice.pdf · 14 Mar 2025`. The file's real name is never changed, and a download uses its real name (zip exports add a number on collision, as EXP-2).
- A file whose every instance is in a tombstoned message (G-17) stays visible as greyed "removed from server, 14 Mar 2026", with its name, size and labels, no preview and no download. Its cached bytes and renditions are deleted when the last instance is tombstoned (FB-14).
- **Noise.** Signature logos (`image001.png`) are non-inline attachments in a lot of Outlook mail and would fill every directory. A file is `trivial` when it is an image under 60,000 pixels (the OCR-5 threshold) or under 8 KB, or when the same image hash appears in 10 or more messages from at least 3 senders and is under 100 KB. The browser adds a visible removable chip `-is:trivial` ("Hiding small and repeated images") by default. The query stays the truth (00 §4 principle 3).

### 4.5 Tags root in detail

- Directory `Clients/Acme` shows **its own files** (effective label exactly `Clients/Acme`) and child directories `Invoices`, `Contracts`. Child counts are recursive distinct files. A **Flatten** toggle lists every file under the directory, recursively, as one list (like `tag:Clients/Acme/*`).
- **Effective labels of a file in a scope** = labels on its in-scope instances (attachment tags) **union** the tags of the in-scope messages that carry it (inherited). A toggle **"Only labels applied to the file itself"** drops the inherited part. Default: inherited on, because message tags exist today and make slice 1 useful on day one. Each edge knows whether it is `direct` or `inherited`, and the leaf shows a small marker for inherited ones.
- A message with several labels puts its files in several directories. A message with no attachments contributes nothing to a file root. A toggle **"Show messages without attachments as .eml"** adds a leaf per such message, named `YYYY-MM-DD_from_subject.eml` (EXP-2 naming), kind `email`, whose preview is the reader's own view. Default off: this is a file browser. The same toggle, when on, also lists each message-with-attachments as an `.eml` leaf, so the whole mail can be filed and browsed.
- Pseudo directories, with reserved segment names that a label cannot take (section 8.6):
  - `~unlabelled`: files with no accepted effective label in scope. The natural to-do list for an agent or the user.
  - `~pending`: files with at least one `proposed` label, grouped first by who proposed it (`~pending/<token or model name>`), then by label path. This is the review queue (section 8.4).
  - `~agent`: the reserved scratch namespace `_agent/…` (section 8.6), hidden unless "Show agent scratch" is on.
- Proposed labels are **not** part of normal directories unless "Include proposed" is on. When it is on they render dashed with the `pending` token and a label, following the AI-content rule of 12 §1.1 (state, not colour).

### 4.6 Paths, ids and URLs

| Thing | Identifier | Stable across |
|---|---|---|
| File | `file_id`: `f_` + base32 of the first 16 bytes of the SHA-256 (26 characters). The full hash is stored. 128 bits is collision-safe inside one user's database. | moves, copies, UIDVALIDITY resets, cache drop and re-sync (content-defined) |
| Instance | `(message, file_id)`. The message is the search `id`, and its stable key is in the row. | moves and copies. After a **cache drop** the numeric id changes and user-owned rows re-link by `stable_key` (03 §3). |
| Directory | the path: typed root plus percent-encoded segments | reindex (paths are data, not ids) |
| Label subtree | the path | rename (a rename leaves an alias, FB-16) |

URLs (deep-linkable; view state in the address, 12 §9, UI-4):

```
/f/label/Clients/Acme/Invoices?q=has:pdf+after:2025&view=grid&sel=f_3k9q…&m=1482&tab=text
/f/person/acme.be?q=lens:"VIP"
/f/folder/Projects%2FQ4
/f/all?q=kind:image+-is:trivial&sort=-date
```

- `:root` is one of the roots above, the rest of the path is the directory. A segment is percent-encoded, so a label segment containing spaces or accents round-trips, and `/` is never inside a segment (it is the separator).
- `q` is the scope query (lens included as `lens:"…"`). `sel` is the selected file. `m` opens a source message in the side sheet. `tab` is the preview tab. `view` is `grid`, `list` or `columns`. `sort`, `flatten=1`, `inherit=0`, `proposed=1` are the toggles.
- A link with an unknown `sel` keeps the directory and shows "This file is no longer in the index" with the directory still open. A link with an unknown directory shows the nearest existing ancestor and says which segment is missing.
- A link copied before a cache drop still works for `sel` (content-defined), and degrades only for `m`, which is resolved again by stable key when the message id 404s and the URL carries `mk=` (a short hash of the stable key, added when the link is built).

## 5. Search integration

### 5.1 Same query, same planner

The browser takes **the same query string and lens** as search (`q`). Everything goes through the planner, so the Ignore choke point of 06 §8 (IGN-7) holds with no new code path: a file is visible only if at least one of its instances belongs to a visible message. A file whose only instances are ignored is absent from every listing, count, facet and thumbnail request (FB-13).

The planner gets one new entry point beside `compile` and `compileSelection`:

```
compileFiles(q query.Query, ...) -> { messageWhere, fileWhere }
```

- **Message-level terms** (from, subject, date, tag, lens, in, thread, free words) decide the set of visible messages, exactly as today.
- **File-level terms** (`filename:`, `ext:`, `mime:`, `kind:`, `attsize:`, `file:`, `filetag:`, `attachment:`, `is:trivial`, and `has:pdf`-style kinds) are evaluated per instance when listing files, and per message (an `exists`) when searching mail. So `has:pdf from:@acme.be` lists only the PDFs of Acme mail, not the other attachments of the same messages.
- The split applies to **top-level AND terms only**. A file-level term inside an OR or a group keeps message semantics (the same rule as facets, FAC-1). The UI says so when it applies: "Inside OR, file filters match the message."

### 5.2 Scope chip bar

The top of the screen is the existing query bar with chips (`LiveSearchBox`, `LiveQueryChips`, CHIP-1 and CHIP-2). The directory is **not** a chip: it is the breadcrumb below. Choosing a file type, a year or a sender in the file facet rail edits `q`, the same way the facet rail does (UI-2). Drag-to-lens is still not built, so "Save as lens" saves the whole scope.

### 5.3 Counts and what happens when the query changes

- Every directory entry carries `files`, `messages` and `bytes`, computed for the current scope.
- When `q` changes, counts are recomputed and the screen stays in the current directory. Child directories with zero files **disappear from the content pane** and stay **dimmed** in the tree pane (the tree is also the drop target for labels, so it must stay complete).
- If the current directory itself has nothing left, it stays open and shows the empty state of 12 §8, with the relaxed suggestion and its count from the planner: "No files match these filters here. Remove 'has:pdf' to see 37 files."
- If the directory no longer exists (label renamed, deleted), the screen shows the nearest ancestor and a notice, never a blank page.
- Counts are read again every minute while the tab is visible (LENS-1 does the same) and after any bulk apply or undo. There is no live push until SSE exists (SKIP-1).
- A large scope never blocks the tree: the tree pane requests counts for visible nodes only, and the content pane is requested separately. Each shows its own loading state.

## 6. Inline visualisation

### 6.1 Rules that apply to every type

1. **Never trust the declared type or the extension.** The worker sniffs the bytes (`net/http` detection plus a small table of our own: `%PDF-`, ZIP with `[Content_Types].xml` and `word/`, `xl/` or `ppt/`, ISO BMFF `ftyp`, and so on) and stores `sniffed_mime` and `kind` on the file. A mismatch between the name or declared type and the bytes is shown as a warning chip ("Named .pdf, content is a Windows program"). Dispatch uses `kind` only.
2. **Executable and script kinds are never previewed** (`exe`, `dll`, `msi`, `js`, `vbs`, `bat`, `ps1`, `lnk`, `scr`, macro-enabled Office `docm xlsm pptm` are previewed only as text extraction, never rendered). They get a "Risky file type" badge. Download still works through the existing hardened path.
3. **Untrusted content never runs in the app origin with credentials.** What the browser receives is one of: (a) a stored rendition the server made (image, JSON model, plain text), (b) original bytes handed to a **sandboxed preview host** (PDF only, section 6.3), (c) original bytes for a native `<img>`, `<audio>` or `<video>` of an allowlisted type.
4. No preview serves HTML, SVG, XML or a script as a document. SVG is shown as escaped source text. HTML attachments are sanitised by the reader's own pipeline (bluemonday on the server, DOMPurify, the frame of `mail/frame.ts`), with remote content blocked, exactly like a message body.
5. **Caps** (all configurable, defaults shown): preview only files up to 50 MB (`files.preview_max_bytes`); images up to 40 megapixels and 25,000 px on a side, checked from the header **before** decoding; text previews read the first 256 KB; spreadsheets the first 5 sheets, 500 rows and 50 columns each; ZIP listings 10,000 entries; ICS 200 events. Over a cap the screen says "Too large to preview" with the size and the download button.
6. **Timeouts and memory.** Rendition jobs run in the worker, one or two at a time, with a 30 s timeout per file (60 s for OCR as OCR-4), no shell, fixed argument lists, a directory of their own, a cleared environment and capped output, the pattern of ATT-3. A tool that hangs is cut off, whatever it holds open.
7. **Decompression bombs.** ZIP and OOXML are read with the existing 32 MB-per-part limit (ATT-3), a 100:1 ratio limit and an entry count limit. Nothing is ever extracted to disk by the preview.
8. Responses that carry file bytes use `X-Content-Type-Options: nosniff`, an explicit content type from the allowlist, and `Content-Security-Policy: sandbox; default-src 'none'`, and `Cache-Control: private, no-store` except thumbnails (section 6.5).
9. Only the user's own files, through their own database (ISO-1). The preview code has no way to name another user's file, and a test proves it (section 14).

### 6.2 The matrix

| Type | Thumbnail | Inline preview | Rendered where | Tools and libraries | Notes |
|---|---|---|---|---|---|
| **PDF** | First page, 320 px JPEG | All pages, zoom, page jump, text selection, search highlight | Thumbnail in the worker (`pdftoppm`, already in the image). Viewer in the browser, inside the sandboxed preview host. | `pdftoppm` (have). **pdf.js** (new frontend dependency, pinned, lazy-loaded with the files route, `isEvalSupported:false`, scripting off, no forms). | pdf.js has had code-execution bugs (CVE-2024-4367), which is why it runs in an opaque-origin frame (6.3). Encrypted PDFs show "Password protected", no prompt. |
| **Images** (PNG, JPEG, GIF, WebP, BMP) | 320 px JPEG | Fit, zoom, pan, rotate, EXIF orientation applied | Thumbnail in the worker (Go `image` plus `x/image`). Preview: native `<img>` of the original when within caps, else of a 2048 px rendition. | Go stdlib, `golang.org/x/image` (webp, bmp, tiff decode). No new heavy dependency. | EXIF and GPS are stripped from every rendition we make. Animated GIF shows the first frame as thumbnail, the GIF itself in preview. |
| **HEIC, AVIF, TIFF** | 320 px JPEG | 2048 px JPEG rendition | Worker | TIFF: `x/image/tiff`. HEIC and AVIF: a spike (S2) on pure-Go WASM decoders (`gen2brain/heic`, `gen2brain/avif`, run under wazero), or else `heif-convert`/`libvips` in the worker image. **No cgo in the web pod.** | If the spike fails, HEIC shows an icon and a download, and the slice ships without it. |
| **DOCX** | "Text card": the first lines of extracted text on a paper-coloured card, drawn by the client | Reading view: headings, paragraphs, lists, tables. Tab for extracted text. | Model built in the worker from the OOXML (Go, existing reader extended). The browser renders a **JSON block model** with Vue components (text nodes only, no HTML parsing). | Go `archive/zip` and `encoding/xml` (have). | Faithful page rendering is slice 5 (LibreOffice, 6.6). Pictures inside the document are not shown in the reading view. |
| **XLSX / CSV** | Text card with the first cells | Sheet tabs and a virtualised table. Values as cached strings. Formulas are never evaluated. | XLSX model in the worker. CSV parsed in the browser, first 5,000 rows. | Go (have). A 60-line CSV parser in the browser, with delimiter detection. | CSV cells that start with `=+-@` are shown as text, never linked. Copy-as-TSV button. |
| **PPTX** | Text card with the title | Slide list: title, text, notes. No layout. | Worker model | Go | Faithful slides are slice 5. |
| **ODT, ODS, ODP** | Text card | Same models as OOXML | Worker | Go (same readers, a different XML) | Later slice. Old `.doc .xls .ppt .rtf` have no reader (ATT-2): icon, metadata, download, and faithful mode only when slice 5 exists. |
| **Plain text, code, JSON, Markdown, logs** | Text card | Monospace view, line numbers, search highlight, JSON pretty-print when it parses, Markdown shown as source in v1 | Browser, from the first 256 KB that the server returns as decoded UTF-8 | Atkinson Hyperlegible Mono (have). No syntax highlighter in v1 (a lazy, language-limited one later). | Charset detected on the server; invalid bytes replaced. Rendered as text nodes only. |
| **HTML** | Text card | Default: source as text. A button "Show safe rendering" opens the sanitised body in the **same frame module as the reader** (`FRAME_SANDBOX`, `FRAME_CSP`, no scripts, remote images blocked). | Sanitised on the server, framed in the browser | bluemonday and DOMPurify (have) | One rendering pipeline for HTML in the whole app. |
| **SVG** | Icon | Escaped source text | Browser | none | Not rendered as an image (ATT download policy). |
| **EML** (message/rfc822) and **MSG** | Mail icon | Nested message shown with the reader (headers, sanitised body, its own attachment list, depth cap 3) | Server parse with the existing `internal/mail` | go-message (have) | Attachments **inside** a nested message are listed under "Files inside" and previewed from there. Promoting them to leaves of the tree is slice 5 (`attachments.parent`). `.msg` (OLE) has no parser: metadata and download only. |
| **ZIP** (and `.jar`, `.docx`-like zips detected as plain zip) | Archive icon with the entry count | Listing: name, size, date, flags (encrypted, path traversal `../`, absolute path, symlink). Nothing is extracted. | Worker reads the central directory | Go `archive/zip` | Names are text, with bidi controls removed. 7z, rar, tar: icon only. |
| **Audio and video** | Icon (no frame grab: ffmpeg is a heavy, exploit-prone dependency) | Native `<audio>` or `<video controls preload=none>` from the same-origin preview URL, range requests supported | Browser | none | Allowlist: mp3, m4a/aac, ogg, wav, mp4, webm. Needs `media-src 'self'` (section 13). Over the size cap: download only. |
| **Calendar (.ics)** | Calendar icon | Event cards: title, time in the user's timezone, place, organiser, attendee count, description (truncated). No RSVP, no URL fetch. | Worker parses to JSON | Go (a small ICS reader; `emersion/go-ical` is a candidate) | `has:calendar` files. Recurrence rules shown as text. |
| **vCard (.vcf)** | Contact icon | Contact cards: name, organisation, emails, phones, address. Embedded photo ignored. | Worker parses to JSON | Go | Each card links to `from:`/`participant:` searches for its email. |
| **Unknown or risky** | Icon by `kind` | Card: sniffed type, size, SHA-256 (copyable), names, warnings, **Text** tab when any text was read, download | n/a | none | Never blank. The card is the fallback for every failure too. |

### 6.3 The sandboxed preview host (FB-8)

Only the PDF viewer runs third-party code that parses hostile bytes in the browser. It runs in a **preview host**: a first-party static page loaded in an iframe with `sandbox="allow-scripts"` and **no `allow-same-origin`**. The frame has an opaque origin: no cookies, no access to the app's DOM or storage, no `fetch` with credentials. The app hands it the bytes by `postMessage` (a transferred `ArrayBuffer`) and receives only size, page count and "ready" events back. If pdf.js is ever exploited, the attacker's script has nothing to read and nothing to call.

This is the reverse of the danger named in 12 §5 (scripts plus same-origin). The CI rule of MAIL-7 must be rewritten, not removed: "every `<iframe>` binds a sandbox constant from a module; `FRAME_SANDBOX` (message bodies) never contains `allow-scripts`; `PREVIEW_HOST_SANDBOX` is exactly `allow-scripts` and never contains `allow-same-origin`." See section 13.

The host's own CSP (meta, in its document): `default-src 'none'; script-src 'self' blob:; worker-src blob:; img-src blob: data:; style-src 'unsafe-inline'`. Whether an opaque-origin frame can load its script and worker from `'self'` or must receive them as text and create blobs is **spike S1**, decided before slice 1 ships PDF. The requirement, not the mechanism, is binding: opaque origin, bytes only by `postMessage`, no network at all from inside.

### 6.4 Where the bytes come from, and the cache

- **Originals.** The web pod fetches the message over IMAP and cuts the part out, as `Attachment()` does today, and streams it. To make that bearable there is a **per-user, best-effort disk cache** in the web pod: `FRK_FILECACHE_DIR/<user>/<aa>/<file_id>`, opened with `os.Root` (EXP-4), LRU, default 512 MB per user, sweep on write. It is never authoritative: losing it costs a fetch. It is **not shared between users** (a hash-keyed cache shared across users would reveal that someone else holds the same file, 02 §8).
- **Renditions** (thumbnail, 2048 px image, document model, text, PDF made from Office) are made by the worker and stored in the user's own database (`file_renditions`, section 9), because web and worker are different pods with no shared disk (DEPLOY-1, EXP-4 shows the cost of disk on one pod). They are derived data: dropped by `frk cache drop`, rebuilt on demand, with an LRU cap (default 1 GB per user, about 60,000 thumbnails at 15 KB each).
- **Encryption at rest.** The same stance as G-12: disk and volume encryption only. Renditions are plaintext in the user's database, like bodies. No application-level encryption, and none of it leaves the deployment.
- **Tombstones.** When the last instance of a file is tombstoned, its cache file and renditions are deleted (G-17).

### 6.5 Thumbnails

- Generated by the worker on queue `files`, **newest first, two at a time**, after the file pass (section 9.3). Images and PDFs eagerly for new mail, and lazily for the backlog: the grid asks for the visible ones first (`POST /files/thumbnails`, which enqueues them at top priority), then polls `GET /files/thumbnails?ids=` with backoff, up to 5 polls, then keeps the icon.
- Size: 320 px on the long side, JPEG quality 72, at most 40 KB. One size in v1 (list and grid both use it; the grid scales it).
- The `<img>` request is `GET /files/{id}/thumbnail` with `Cache-Control: private, no-cache` and `ETag` = file id + rendition version. The browser revalidates every time, and the server runs the visibility check on every revalidation (an ignored file stops serving at once). It is cheap: a 304 has no body.
- Document kinds use the client-drawn **text card**, which needs no rendition: the first 160 characters of the extracted text, in the paper token, with the kind icon. It is free, it shows something real, and it exists for every file that has text.

### 6.6 Faithful Office rendering (slice 5, optional)

`files.office_engine: none | libreoffice` (default `none`). When on, a separate sidecar (its own container, no network, read-only root, 30 s and memory limits, macros disabled, fresh profile per job, the pattern of the Chromium sidecar, 14 §1) converts DOC, DOCX, XLS, XLSX, PPT, PPTX, ODF and RTF to PDF. The PDF becomes a rendition and opens in the same preview host. It costs about 500 MB of image and a new attack surface, so it is off until the reading views prove insufficient (FB-9).

### 6.7 Highlighting the searched words, and the OCR overlay

- The scope query's positive words (the planner already returns `Words`, HL-1) are passed to the preview as `hl=`. Text views mark them with the existing `MarkedText`. The PDF host receives the terms by `postMessage` and uses pdf.js's find controller for text-layer PDFs.
- **OCR overlay** (slice 4): for scans and pictures, the OCR job additionally stores word boxes (tesseract TSV, page size, coordinates) in `file_ocr_boxes`, capped at 256 KB per file. The preview draws highlight rectangles over the page or image where the searched words were read, which is the only way to show *why* a scan matched. Without stored boxes the text tab still shows the matched words.
- **Text tab.** Every file has a **Text** tab showing what was extracted (`file_texts`): the text, whether it came from `extract` or `ocr`, the language configured for OCR, and the note when none was read ("too large", "waiting for OCR"). It is plain text, copyable, and it is the quickest way to see whether an OCR or an agent will have useful input. "Read again with OCR" (choose languages) is a later action that re-queues one file.

## 7. Linking back to the email

A file can come from several messages. The **Messages** tab of the preview (and the context card in the grid) lists its instances in scope, newest first.

| Element | Content |
|---|---|
| Context card | From (name and address), date, subject, the file's name in that message, the message's folders, tags (solid for accepted, dashed for proposed), a first line of the note when present, and "read/unread" the app's own way (G-03a) |
| **Show message** (`s`) | Opens the message in the existing reader as a **side sheet** over the browser. The route stays `/f/...` and gets `?m=<id>`. `Esc` closes the sheet and focus returns to the leaf it came from. Scroll position, selection and directory are untouched. |
| **Show conversation** | `/m?q=thread:<id>` (THREAD-3). This leaves the browser. A "Back to files" breadcrumb appears in the mail view and the browser restores its state from the address. |
| **Show in folder** | `/m?f=<folder>&m=<id>` (the live folder view). |
| **All messages with this file** | `/m?q=file:<file_id>` (new term). Answers "every message that carried it" (06 §7). |
| **Download** (`d`) | The existing attachment download, with the original name. |
| **Ignore message** | The existing ignore action on that instance's message. The file disappears from the scope unless another visible message carries it. |

The reader sheet reuses `LiveReader` unchanged, with one addition: the attachment it was opened from is highlighted.

## 8. Labels, AI and MCP workflow

### 8.1 End to end

1. The user creates an MCP token in Settings, ticks `mail:search`, `mail:attachments` and `organize:write` (opt-in, never pre-ticked, G-35), and chooses restrictions (a lens, a date floor).
2. The agent calls `list_tags` to learn the existing tree and its guidance text, then `search_attachments` with a query (`has:pdf after:2025 -is:trivial`) and reads `get_attachment_text` for candidates. Filenames and text arrive wrapped as untrusted data (8.7).
3. It creates labels and applies them: `tag_attachments` (one file) or `tag_messages` (a whole message). Every write lands as `proposed`, with the token name, a confidence and a rationale.
4. The user opens **Tags › ~pending › <agent name>**, walks the proposed tree with previews, and approves or rejects by file, by directory or by selection. Bulk approve and reject are staged and undoable like every bulk action (12 §7). Approved labels become normal directories.
5. Rejections are remembered so the agent is not asked to make the same mistake: `tag_feedback` returns counts and a few rejected examples for its own token.
6. The same loop runs with the app's own AI in P5 and P6, as another actor: `model:<name>`.

### 8.2 Label target: message or file (FB-3)

The two options:

| | Message-level only | Attachment-level as well |
|---|---|---|
| Model | Exists (`content_tags`) | New `attachment_tags` beside it |
| Browse by label | Every attachment of a labelled message inherits the label, including unrelated ones (a contract and the photo sent with it are both "Contracts") | A file can be "Contracts" while its neighbour is "Photos" |
| Agent | One call per message | One call per file, or per message for both |
| Migration | none | One new table, one new bulk kind, planner terms. No change to existing rows. |

**Recommendation: both, with one label namespace.** Message labels keep working and are inherited by default. File labels are written at the **instance** `(content_id, file_id)`, and **read** at the file. In the UI, labelling a leaf writes to **all of its instances in scope**, so one drop labels the 7 copies. Two reasons for instance-level writes and not a global hash label:

- **MCP restrictions stay true.** A token restricted to lens "VIP" writes only to instances the planner shows it. A label keyed by the bare hash would also mark copies in mail the token may not see, and would leak label names from outside its scope into its view.
- **Everything else stays per message:** ignore, tombstones, tags re-link by `stable_key` after a cache drop, undo restores exact rows.

Keying by `(content_id, file_id)` and not `(content_id, idx)` is deliberate: `idx` shifted once already when inline handling changed (ATT-6), while the hash is content-defined. A later feature may auto-label new copies of an already labelled file ("repeat copies inherit"), as a rule, not as a model change.

### 8.3 Provenance on every label (FB-5)

Both link tables (`content_tags`, `attachment_tags`) gain the same columns:

| Column | Meaning |
|---|---|
| `status` | `accepted` (default, all existing rows), `proposed`, `rejected` |
| `actor_kind` | `user`, `rule`, `token`, `model`, `import` (maps the existing `source`) |
| `actor_id`, `actor_name` | token id or rule id, and the **name at the time** (a renamed or revoked token must still read correctly) |
| `model` | the model name when AI |
| `confidence` | 0 to 1, optional |
| `rationale` | at most 500 characters, plain text, never rendered as markup |
| `batch_id` | the bulk batch or MCP call that wrote it |
| `decided_at`, `decided_by` | when and how a proposal was accepted or rejected |

The existing `source` column stays for compatibility and keeps its check. New rows set both.

Everything that reads tags applies **one predicate** for visibility of a label (written once, like IGN-7): normal views and `tag:` see `accepted` only. `tag:?Clients/*` includes `proposed` (the same `?` convention as `cat:?`, 05 §1). `rejected` rows are never shown, only kept so that the same proposal is not repeated and so undo is exact. Counts in `ListTags` use the same predicate.

### 8.4 Pending review (FB-6)

- **Agent writes are `proposed` by default**, whatever the tool. A token may be given `auto_accept` in its restrictions (off by default, shown with a warning in Settings), which writes `accepted` directly. User and rule writes are `accepted`.
- The review surface is the `~pending` directory plus the same keys as the P6 review queue (12 §3.3): `y` approve, `n` reject, `e` edit the label path, `→` next. A footer reads "Approve 45 proposed labels from claude-desktop · undo for 24 h".
- Approve or reject is a **bulk action** in the existing system: new kinds `tag.accept` and `tag.reject` (for messages) and `filetag.accept`, `filetag.reject` (for files), staged, applied, undone exactly. A selection can be a query, for example `tag:?Clients/Acme/* proposed-by:"claude-desktop"`.
- `organize:write` (G-35) is the right to propose. The right to **accept** belongs to the signed-in user only. A token can never accept, reject or edit another actor's label.
- A small count of pending proposals shows on the Tags root and in the sidebar. It is a state notice, not a feed (P-6).

### 8.5 Rename, merge, move of subtrees (FB-15, FB-16)

Because links point at `tag_id`, a rename or move is only an update of names.

- **Rename or move** `Clients/Acme` to `Customers/Acme`: every tag with that prefix is renamed in one transaction. Preview first: "Renames 5 labels, affects 1,204 messages and 311 files."
- **Merge**: when a target name already exists, its links are moved, duplicates dropped (prefer `accepted` over `proposed`, earliest `created_at`), the source tag deleted. Preview names the merges.
- Both are operations with an **inverse stored** (`tag_ops`, `tag_op_changes`), so undo within 24 h is exact, the same promise as TAG-4.
- A rename leaves an **alias** for 30 days (`tag_aliases`). An agent that still calls with the old path gets the renamed label and a `renamed_to` warning, and does not silently recreate the old name.
- Structural operations (rename, move, merge, delete) are **human only**. There is no MCP tool for them.
- Tree editing is a drag in the tag tree, with `⌥↑/↓/←/→` as the keyboard path (the same family as the category tree editor, 12 §4).

### 8.6 Agents and labels: safety list (FB-7)

| Risk | Rule |
|---|---|
| Label explosion | At most 5,000 tags per user, and 200 **new** tags per token per 24 h (configurable, shown in the token's activity). Applying a label that does not exist is refused with the list of missing names unless the call says `create_missing: true`. A typo then costs a 422, not a junk label. |
| Depth and length | At most 6 segments, 40 characters per segment, 128 characters in total. This raises TAG-1's 64 total (FB-17). |
| Name validation | Unicode NFC. Each segment is trimmed and not empty. No control or format characters, including bidi overrides (U+202A to U+202E, U+2066 to U+2069) and zero-width characters. A segment is not `.` or `..`. `/` is the separator and cannot appear inside a segment. Case-insensitive uniqueness stays. A new name whose skeleton matches an existing one (for example a Cyrillic look-alike) is refused for tokens and warned for users. |
| Reserved namespaces | A top-level segment starting with `_` or `~` is reserved. `~unlabelled`, `~pending` and `~agent` are pseudo directories and cannot be tags. `_agent/<token name>/…` is a **scratch space**: an agent may create and apply labels there without review (`accepted`), because nothing there is the user's filing. It is hidden unless "Show agent scratch" is on, and it is excluded from the user's counts by default. Existing tags that collide (a user tag starting with `_`) are listed by the migration check and renamed by the user before the rule is enforced. |
| Volume | At most 500 ids per `tag_messages` or `tag_attachments` call, or one query selection with `dry_run` first. 20,000 label applications per token per hour. The existing 60 calls per minute stays (10 §5). Over 1,000 applications in one call are staged and need the user to apply them, the same confirm as 12 §7. |
| Overwriting people | A token may remove only labels **it** proposed. It cannot remove or replace a user's labels, a rule's labels or another token's. |
| Structure | No rename, move, merge or delete from MCP. |
| Scope | Restrictions (lens, mailbox, date floor) are AND-ed into the selection by the planner. A file id is resolved only **inside** the restricted scope, and results count only in-scope instances, so a token cannot probe whether a file exists elsewhere. Ignored mail cannot be labelled (TAG-3). |
| Prompt injection | Filenames, attachment text, subjects and rationales written by **other** agents are attacker-controlled. The MCP layer returns them inside an `untrusted` object with the standing preamble of 10 §5, strips control and bidi characters, truncates filenames to 200 characters and never returns a filename as a path. Attachment text is capped at 64 KB per call (10 §5). The same wrapper is used by P5/P6's own pipelines (07 §9). |
| What a hostile filename can do | Nothing beyond text. It is never used to build a path, a command or a label. Labels are written from the agent's **arguments**, validated by the rules above, and never from content. |
| Inputs from the agent | Label names and rationales are validated and length-capped. A rationale is stored and shown as plain text only. |
| Audit | Every MCP write goes to the control `audit_log` (`actor_kind=token`) and the per-token activity log (10 §3), and to the user's own `activity` table (`kind`: `tag_propose`, `tag_accept`, `tag_reject`, `tag_rename`, `tag_merge`) with counts. The `activity.kind` check constraint in migration 00004 needs extending. |

## 9. Data model

All tables are in each **user's own database** (DB-1, ISO-1), so there is no `user_id` column. Derived tables are dropped by `frk cache drop`. User-owned tables are not. The sketches follow the style of migrations 00008 and 00012.

### 9.1 Files and per-file facts (derived, rebuildable)

```sql
-- One row per distinct file content. Derived from the mail: dropped and rebuilt with the cache.
create table files (
  file_id        bytea primary key,                 -- sha256 of the decoded attachment bytes
  size_bytes     bigint not null,
  sniffed_mime   text not null,
  kind           text not null,                     -- pdf image docx xlsx pptx odf text html svg eml zip audio video ics vcf exe other
  ext            text,                              -- from the sniffed type, else the first name seen, lower case
  width int, height int, pages int,
  is_trivial     boolean not null default false,    -- 4.4
  type_mismatch  boolean not null default false,
  risky          boolean not null default false,
  first_seen_at  timestamptz not null,
  text_state     text not null default 'pending'    -- pending | read | none | waiting-ocr | failed
);
create index files_kind_idx on files (kind);

alter table attachments add column file_id bytea references files;
alter table attachments add column filed boolean not null default false;   -- the file pass has read this message's attachments
create index attachments_file_idx on attachments (file_id);
create index attachments_ext_idx on attachments (lower(filename) text_pattern_ops);

-- Text per file (the Text tab, and `attachment:`). One row however many messages carry the file.
create table file_texts (
  file_id bytea primary key references files on delete cascade,
  text   text not null,                              -- at most 128 KB (ATT-3)
  source text not null check (source in ('extract', 'ocr')),
  lang   text,
  updated_at timestamptz not null default now()
);

-- Renditions: thumbnails, 2048 px images, document models, PDF made from Office. Capped and evicted by last use.
create table file_renditions (
  file_id bytea not null references files on delete cascade,
  kind    text not null,                             -- thumb | image2048 | model | pdf
  version int  not null default 1,
  mime    text not null,
  data    bytea not null,
  bytes   int generated always as (octet_length(data)) stored,
  created_at timestamptz not null default now(),
  last_used_at timestamptz not null default now(),
  primary key (file_id, kind)
);
create index file_renditions_lru_idx on file_renditions (last_used_at);

-- Word boxes from OCR, for the overlay (slice 4).
create table file_ocr_boxes (
  file_id bytea not null references files on delete cascade,
  page int not null, width int not null, height int not null,
  boxes jsonb not null,                              -- [[x,y,w,h,"word"], ...], capped at 256 KB per file
  primary key (file_id, page)
);
```

The existing `contents.attachment_text` and the search vectors **stay as they are** (ATT-1). `file_texts` is additive: the text pass and the OCR job write both.

### 9.2 Labels (user-owned)

```sql
alter table content_tags
  add column status text not null default 'accepted' check (status in ('accepted','proposed','rejected')),
  add column actor_kind text, add column actor_id bigint, add column actor_name text,
  add column model text, add column confidence real check (confidence between 0 and 1),
  add column rationale text check (length(rationale) <= 500),
  add column batch_id bigint, add column decided_at timestamptz, add column decided_by text;
create index content_tags_status_idx on content_tags (tag_id, content_id) where status <> 'accepted';

create table attachment_tags (
  content_id bigint not null references contents on delete cascade,
  file_id    bytea  not null,                        -- no foreign key: user-owned, re-linked after a rebuild
  tag_id     bigint not null references tags on delete cascade,
  stable_key text   not null,                        -- the message's stable key (03 §3)
  status text not null default 'accepted' check (status in ('accepted','proposed','rejected')),
  source text not null default 'user' check (source in ('user','rule','ai','mcp','imap')),
  actor_kind text, actor_id bigint, actor_name text, model text,
  confidence real check (confidence between 0 and 1), rationale text check (length(rationale) <= 500),
  batch_id bigint, created_at timestamptz not null default now(), decided_at timestamptz, decided_by text,
  primary key (content_id, file_id, tag_id)
);
create index attachment_tags_tag_idx on attachment_tags (tag_id, status, content_id);
create index attachment_tags_file_idx on attachment_tags (file_id);

alter table tags add column description text check (length(description) <= 500);   -- "what belongs here": guidance shown to agents
alter table tags add column depth int generated always as (length(name) - length(replace(name, '/', '')) + 1) stored;

create table tag_aliases (old_name text primary key, tag_id bigint references tags on delete cascade, until timestamptz not null);
create table tag_ops (id bigint generated always as identity primary key, kind text not null, payload jsonb not null,
  inverse jsonb not null, state text not null default 'applied', created_at timestamptz not null default now(), expires_at timestamptz not null);

-- File-level bulk batches: a sibling of bulk_batches, so the existing table and its tests do not change.
create table bulk_file_changes (
  batch_id bigint not null references bulk_batches on delete cascade,
  content_id bigint not null, file_id bytea not null,
  prev_status text, prev_source text, prev_created_at timestamptz,
  primary key (batch_id, content_id, file_id)
);
-- bulk_batches.kind check gains: 'filetag.add','filetag.remove','tag.accept','tag.reject','filetag.accept','filetag.reject'.
```

`stable_key` on `attachment_tags` is the re-link path: after `frk cache drop` the message is rebuilt with a new `content_id`, and the row re-attaches by `stable_key`, with `file_id` unchanged because it is content-defined.

### 9.3 The file pass

Attachments are read once already (text pass, ATT-1, and the OCR job, OCR-3). The **file pass** extends them, so no new IMAP traffic is added for new mail.

- **New mail:** the text pass already holds the attachment bytes. It now computes the SHA-256, sniffs the type, reads the image or PDF header for dimensions and pages, sets `attachments.file_id`, inserts `files`, writes `file_texts`, sets `filed`, and enqueues a `files` job for the thumbnail. The per-message `attachment_text` behaviour is unchanged.
- **Existing mail (backfill):** a River job on its own queue `files`, with one worker per user, newest first, 8 messages at a time, picked up by the two-minute poll (SYNC-4, OCR-2). It fetches each message with `BODY.PEEK`, and does the same work. It sets `filed` and never touches `attachments_read`, so it does **not** repeat the full re-read of ATT-4 and OCR keeps its text. **Cost note:** one IMAP fetch per message with attachments, the same order as the first attachment pass (SCALE-3: 100,000 messages in 3 min 13 s for the whole text pass). The honest estimate for 50,000 attachments in 20,000 messages is tens of minutes of fetching plus thumbnail time, which must be measured (acceptance, section 14), not assumed.
- Status for the UI: "Files: 62% prepared" as a `pending` notice on the browser (the index-building notice of 12 §8).

### 9.4 Indexes and the directory query

Targets: 100,000 messages, about 50,000 attachments (about 30,000 distinct files), up to 5,000 tags, 20,000 instances in a typical scope.

The query shape for `Tags` at path `P` (depth `d`) is:

```sql
with inst as (                                     -- instances in scope: the planner's selection joined to attachments
  select a.content_id, a.file_id from attachments a
  where a.content_id in (<compileFiles messageWhere>) and a.file_id is not null and <fileWhere>
),
edges as (
  select i.file_id, i.content_id, ct.tag_id, true as inherited
    from inst i join content_tags ct on ct.content_id = i.content_id and ct.status = 'accepted'
  union all
  select i.file_id, i.content_id, at.tag_id, false
    from inst i join attachment_tags at on at.content_id = i.content_id and at.file_id = i.file_id and at.status = 'accepted'
),
named as (                                         -- the tags table is tiny, so the prefix test is a scan of at most 5,000 rows
  select e.file_id, e.content_id, t.name, e.inherited from edges e join tags t on t.id = e.tag_id
  where lower(t.name) = lower($P) or lower(t.name) like lower($P) || '/%'
)
select split_part(substr(name, length($P) + (case when $P = '' then 1 else 2 end)), '/', 1) as seg,
       count(distinct file_id) as files, count(distinct content_id) as messages
from named group by seg;
```

The rows of a directory's own leaves are the same CTE filtered to `lower(name) = lower($P)`, paged by keyset `(sort key, file_id)`. Why not ltree or a materialised path: the tag **names** are the source of truth, the table that is prefix-scanned is tiny, and the work that grows with the mailbox is the join from `tag_id` to links, which `content_tags_tag_idx` and `attachment_tags_tag_idx` serve. A closure table or a cached count per tag is the escape hatch if the target is missed (same stance as SKIP-2: measure first).

Perf target: **p95 < 150 ms** for a directory listing (children with counts plus the first 100 leaves) on the 100,000-message seeded mailbox with an unfiltered scope, and **< 300 ms** with a keyword and two file filters (the SCALE-1 bar for search). Root roots other than Tags use the same shape with a different `named` CTE (`from_domain`, `mailboxes`, `received_at`, `kind`).

## 10. API

Base `/api/v1`, Huma, session cookie plus CSRF, `problem+json` errors, keyset cursors, `limit ≤ 200`, as 13. Token access (`token-ok`) exists only for the rows marked (T).

### 10.1 Endpoints

| Method and path | Purpose |
|---|---|
| `GET /files/list?root=&path=&q=&sort=&flatten=&inherit=&proposed=&cursor=&limit=` | Children of a directory: `dirs[]` (`segment`, `path`, `files`, `messages`, `bytes`, `pending`), `files[]` (leaf rows, section 10.2), `next_cursor`, `partial`, `as_of`. `root` in `label, person, folder, date, type, all`. |
| `GET /files/tree?root=&path=&q=&depth=` | Directories only, with counts, for the tree pane. Zero-count nodes included and flagged `empty`. |
| `GET /files/stats?root=&path=&q=` | Totals and the file facets for the rail: `kinds[]`, `years[]`, `senders[]`, `sizes[]`, each top 20, disjunctive as FAC-1. |
| `GET /files/{file_id}` | One file: facts, names, labels (with provenance), `copies`, `messages` count, warnings. |
| `GET /files/{file_id}/context?q=&cursor=` | Instances in scope: message id, stable-key hash, from, date, subject, folders, tags, note marker, name in that message. |
| `GET /files/{file_id}/thumbnail` | The stored thumbnail, `image/jpeg`. 404 when none, 200 with `ETag`, `Cache-Control: private, no-cache`. |
| `POST /files/thumbnails` `{file_ids[≤100]}` | Enqueue visible ones at priority. Returns `ready[]` and `queued[]`. |
| `GET /files/thumbnails?ids=` | Status of queued ones. |
| `GET /files/{file_id}/preview` | What the preview needs, by `kind`: a **JSON model** (`application/json`) for text, office, ics, vcf, zip listings and nested mail, or the original bytes with an allowlisted type for images, audio, video and PDF. `?m=<message id>` picks which instance to fetch from, for the IMAP read. Range supported. |
| `GET /files/{file_id}/text` | The Text tab: `{text, source, lang, note, truncated}`. Plain text, capped. |
| `GET /files/{file_id}/download` | The existing hardened download, by file id, with the original name. `POST /files/download` `{selection}` becomes an **attachments zip** export (09 §1, `kind: attachments-zip`). |
| `POST /files/label` `{selection, add[], remove[], target: file|message, status}` | Stages a bulk batch (`filetag.add`, `filetag.remove`, `tag.add`, `tag.remove`). Apply and undo are the existing `POST /bulk/{id}/apply` and `/undo`. |
| `POST /tags/decide` `{selection, decision: accept|reject}` | Stages `*.accept` or `*.reject`. |
| `POST /tags/rename` `{from, to, mode: rename|merge, dry_run}` | Subtree rename or merge, with preview and stored inverse. Human only. |
| `GET /tags?prefix=&query=&include_proposed=` | Extended: `description`, `depth`, `pending` counts; when `query` is given, counts are for that scope. |

### 10.2 Leaf row

```json
{
  "file_id": "f_3k9q7c2m5n8r1t4v6w0x2y4z6a", "name": "invoice_3.pdf", "also_named": ["Factuur 3.pdf"],
  "kind": "pdf", "mime": "application/pdf", "size_bytes": 217344, "pages": 2,
  "copies": 3, "messages": 2, "last_seen": "2025-03-14T14:02:00Z",
  "labels": [{"path": "Clients/Acme/Invoices", "via": "file", "status": "accepted"}],
  "has_thumbnail": true, "text_state": "read", "warnings": ["type_mismatch"], "removed": false
}
```

Every response is computed by the planner with visibility, so `files` never includes a file with no visible instance. The response never includes a filename as anything but a string field. An unknown `file_id`, or one from another user's database, is `404 file-not-found` (no difference between the two, 14 §1).

### 10.3 MCP tools that P4 must have (section 16 lists them as a checklist)

Reads: `search_attachments`, `get_attachment_text`, `get_attachment` (exists, gains `file_id`), `list_tags`, `get_message` (attachments carry `file_id` and tags). Writes (`organize:write`): `create_tag`, `tag_messages` (exists, extended), `tag_attachments`, `tag_feedback`. Details in section 16.

### 10.4 Search language additions

Only what is missing. Existing: `has:pdf|image|docx|xlsx|attachment|note`, `filename:` (glob), `size:` (message size), `tag:`, `in:`, `from:`, `date:`.

| Term | Meaning | Level |
|---|---|---|
| `label:` | alias of `tag:` | message |
| `filetag:` | the attachment carries this tag (`filetag:Clients/*` for the branch) | file |
| `tag:?…` | include `proposed` labels | message |
| `proposed-by:<name>` | proposed by this token, rule or model | message and file |
| `has:tag` and `has:filetag` | any accepted label (negate for unlabelled) | message, file |
| `ext:pdf` | extension of the sniffed type (not the name) | file |
| `mime:application/pdf` | sniffed type, with `*` | file |
| `kind:image` | one of the kinds in 9.1 | file |
| `attsize:>5MB` | size of the file. `size:` stays the message size. | file |
| `atts:>3` | number of attachments of the message (not `attachments:`, which reads too close to the refused `attachment:`) | message |
| `copies:>1` | the same file appears in more than one message | file |
| `file:f_…` | this file, by id | file |
| `is:trivial` | the noise flag of 4.4 | file |
| `attachment:word` | words in attachment text (the field already reserved in 05 §1 and refused today). Evaluated in two steps: candidates from the `D`-weight of the existing vectors, then confirmed per file against `file_texts`. No second full-text index. | file |
| `has:ics`, `has:vcard`, `has:zip`, `has:audio`, `has:video`, `has:pptx`, `has:text` | more kinds for `has:` (extends the list in the planner error text) | message |

`path:` is **not** added. A directory is already a query (`Predicate`, 4.2), and a `path:` term would be a second way to say `tag:`, `in:` or `date:`.

## 11. UI

### 11.1 Layout (desktop, ≥ lg)

Three panes, like the main screen (12 §3.1), resizable with `FrkResizer` and the keyboard, widths persisted.

```
┌──────────────────────────────────────────────────────────────────────────────────────────────┐
│ ▣  [ has:pdf  after:2025  -is:trivial  ⌄ · filter files… ]            ⌘K   ◐   avatar      │ scope chip bar
├───────────────┬───────────────────────────────────────────────┬──────────────────────────────┤
│ Root ⌄ Tags   │ Tags › Clients › Acme › Invoices     ⊞ ≡ ⫼   │  invoice_3.pdf               │
│ ▾ Clients 212 │ 4 folders · 37 files · 52 messages  ⇅ name ⌄   │ ┌ Preview ─ Text ─ Details ─┐│
│   ▾ Acme  131 │ ┌────┐ ┌────┐ ┌────┐ ┌────┐                     │ │ ┌──────────────────────┐ ││
│     Invoices  │ │ 📁 │ │ 📁 │ │ 📁 │ │ 📁 │  folders first       │ │ │  (pdf page 1 of 2)   │ ││
│     Contracts │ │2023│ │2024│ │2025│ │Misc│                     │ │ │  highlight: "Ghent"  │ ││
│   ▸ Globex 81 │ └────┘ └────┘ └────┘ └────┘                     │ │ └──────────────────────┘ ││
│ ▸ Personal    │ ┌────┐ ┌────┐ ┌────┐ ┌────┐ ┌────┐             │ │ ‹ 1 / 2 ›  −  +  ⤢        ││
│ ~ Unlabelled  │ │ PDF│ │ PDF│ │IMG │ │ PDF│ │ XLS│  thumbnails  │ └───────────────────────────┘│
│ ~ Pending  41 │ │inv3│ │inv2│ │scan│ │ctr │ │q4  │             │  From  Jan Peeters           │
│ ▸ Agent scr.  │ └────┘ └────┘ └────┘ └────┘ └────┘             │  Sent  14 Mar 2025           │
│               │ 3 copies · 2 messages     ▢ selected 2          │  Subject  Re: Ghent renov…   │
│ Show empty ☐  │ [Tag these…] [Download zip] [Ignore]            │  Tags  Clients/Acme/Inv… ✕ + │
│               │                                                │  [Show message] [Conversation]│
└───────────────┴───────────────────────────────────────────────┴──────────────────────────────┘
   tree 248px              content (min 420px)                     preview / details (min 360px)
```

- **Left pane**: the root picker and the tree. `role=tree`. Counts are distinct files in scope; zero-count nodes are dimmed, not hidden (they are drop targets). Pseudo directories are separated by a hairline.
- **Content pane**: three views, switched with `v` and remembered.
- **Right pane**: tabs **Preview**, **Text**, **Details**, **Messages**. It follows the focused leaf after 120 ms, and an explicit select pins it.

### 11.2 Views

**Grid of thumbnails** (above). Cell 160 px, name under the thumbnail (two lines), kind badge, copies badge when > 1, a dashed outline and the `pending` tone for proposed labels, a greyed cell for removed files.

**List / details** (default for keyboard and screen-reader use):

```
 ▢  Name                     Kind   Size    Date         From            Labels              Copies
 ▢  📁 2025                  folder   —      —            —               —                       —
 ▢  invoice_3.pdf            PDF    212 KB  14 Mar 2025  Jan Peeters     Clients/Acme/Inv…          3
 ▢  scan_0412.jpg            Image  1.4 MB  02 Apr 2025  acme.be         ┄Clients/Acme/Misc┄        1
 ▢  q4_budget.xlsx           Excel   88 KB  09 Apr 2025  Lea Marchal     Finance/Budget             2
```

`┄…┄` means a dashed, proposed label. Columns are sortable and configurable, compact (28 px) and comfortable (40 px) densities, virtualised over 50 rows (12 §10).

**Columns (Miller)**, for deep hierarchies:

```
│ Clients  ▸ │ Acme      ▸ │ Invoices  ▸ │ invoice_3.pdf          │
│ Personal ▸ │ Globex    ▸ │ Contracts ▸ │ invoice_2.pdf          │
│ Finance  ▸ │ …           │ Misc        │ … (preview in the last column)
```

Each column is a listbox. `→` moves into a directory, `←` back. Preview takes the last column when wide enough.

**Preview pane**, for a PDF, an image, a spreadsheet and a zip:

```
┌ invoice_3.pdf · PDF · 212 KB · 2 pages ─────────────── ⤢ quick look  ⬇ download ┐
│ [Preview] [Text] [Details] [Messages 2]                                          │
│ ┌────────────────────────────────────────────────────────────────────────────┐  │
│ │  ‹ 1 / 2 ›   −  100%  +   ⟲     find: Ghent  (3 matches)                   │  │
│ │                                                                            │  │
│ │    Invoice 3 – Ghent renovation      ▒▒▒▒ highlighted words ▒▒▒▒           │  │
│ └────────────────────────────────────────────────────────────────────────────┘  │
│ ⚠ Read from a scan by OCR (eng+nld). Text tab shows what the search sees.       │
└──────────────────────────────────────────────────────────────────────────────────┘
```

Spreadsheet: sheet tabs above a virtual table, with "Showing 500 of 12,044 rows, first 5 of 9 sheets." ZIP: a listing table with warning flags on risky entries.

### 11.3 Selection, bulk and drag-and-drop

- Selection follows the message list: `x` toggles, `⇧x` or shift-click ranges, `*a` all loaded, `*n` none. "All N files of this directory" is a **query selection** (the directory's predicate plus the scope), not a list of ids, so it can be 10,000 files (12 §7).
- Bulk actions sit in the existing **staging tray**: "Tag 37 files 'Clients/Acme/Invoices'. Preview: 5 samples, by folder…. [Apply] [Discard]". Over 1,000 names the count on the button (TAG-5). Apply, undo (`z`, 24 h) and drift are the existing mechanism. New staged kinds: `filetag.add`, `filetag.remove`, `tag.accept`, `tag.reject` and the file versions. Export (`Download zip`) and Ignore reuse the export dialog and ignore action on the selected files' messages.
- **Drag to label**: dragging files onto a tree node **adds** that tag (a copy, with a `+` cursor). With `⌥` held, or from the menu "Move to…", it **moves** within the Tags root: remove the current directory's tag and add the target's. A drop never applies at once: it stages a batch and the tray shows it with Apply, and for one file or a small selection a toast "Labelled 3 files Clients/Acme. Undo" applies immediately, because the tray would be slower than the action (12 §7 only requires the tray for large sets). The toast is the undo, exactly as tags today. A drop defaults to **file level**; the toast offers "Label the whole message instead".
- **Keyboard alternative to drag** (required by 12 §10): `l` opens the tag picker for the selection (the same `LiveTagDialog`, extended with a path field and the tree), and the "Move to…" action opens the same picker. Every drag has this path.
- The picker completes label paths with counts, shows `description` from the tag, and for agents and humans alike shows depth and length limits inline.

### 11.4 Keyboard

Consistent with 12 §6. New keys are used only in this view, and none overrides a global key.

| Keys | Action |
|---|---|
| `j / k`, `↓ / ↑` | next / previous item. In the grid, `←/→` also move, `↑/↓` move by row. |
| `Enter`, `o` | directory: open. File: quick look (full-width preview). |
| `u`, `Backspace`, `⌥↑` | up one directory |
| `Esc` | closes the top layer: quick look, then message sheet, then selection, then the tag picker |
| `Tab`, `⇧Tab` | next / previous pane (tree, content, preview) |
| `x`, `⇧x`, `*a`, `*n` | select (as the message list) |
| `l` | tag picker for the selection (or the focused file) |
| `s` | show the source message (side sheet). `S` shows the conversation. |
| `d`, `⇧d` | download, download selection as a zip |
| `v` | cycle grid / list / columns |
| `]` | toggle the preview pane (same key as the reader) |
| `[` | collapse the tree |
| `i` | jump to the Details tab |
| `y`, `n`, `e` | approve / reject / edit the label, in `~pending` |
| `z` | undo the last action |
| `/`, `?`, `⌘K` | focus the scope bar, show the sheet, palette |

The palette gains: "Go to label…" (fuzzy over the full tree, with counts), "Show files in…", "Tag selected files…", "Approve pending from…", and the existing chained grammar works with files ("select kind:pdf › tag Clients/Acme › …").

### 11.5 Narrow screens

- **md**: the tree collapses to a drawer opened from the breadcrumb, the preview becomes an overlay sheet, and the grid stays.
- **< md**: one column with stacked navigation: root picker, then the directory list, then the file, then preview full screen. The scope bar stays on top. Touch targets are ≥ 44 px. Drag is replaced by a long-press menu ("Tag…", "Move to…"). Reading and browsing are first-class on a phone (G-39). Label management and the pending review queue are usable but desktop-first.

### 11.6 Theme and tokens

Tokens only, no raw hex (lint rule of 12 §10). Directories use `frame`, selection `registered`, **proposed labels `pending` plus a dashed outline and the word "proposed"**, removed files greyed with text, risky files `franked` for the badge only. Tag hues are the ten categorical slots (TAG-7) through `var(--frk-hue-n)`. The text card draws on `paper` with `ink`, and kind icons are `@mdi/js` outline variants. The PDF preview host receives a tokens object by `postMessage` at load (it has no access to the page's CSS), built from `theme/tokens.ts`, so that it follows light and dark with no hex of its own.

### 11.7 Accessibility

- Tree pane: `role=tree`, items `role=treeitem` with `aria-level`, `aria-setsize`, `aria-posinset`, `aria-expanded`, `aria-selected`, roving tabindex, type-ahead, `*` expands siblings (ARIA Authoring Practices tree).
- List view: `role=grid` with `aria-multiselectable`, row selection, column headers with `aria-sort`. If rows can expand inline later, it becomes `treegrid`.
- Thumbnail grid: `role=listbox`, `aria-multiselectable`, 2D arrow navigation, each option labelled "invoice_3.pdf, PDF, 212 KB, from Jan Peeters, 14 March 2025, labelled Clients/Acme/Invoices, 3 copies". Thumbnails have `alt=""` (the name carries the meaning).
- Live region (polite): navigation ("Clients, Acme, Invoices. 4 folders, 37 files."), selection counts, staged and applied actions ("Labelled 12 files Clients/Acme. Undo available."), and count changes after a query edit ("37 files, was 52").
- Preview: the frame has a title; the host announces "page 2 of 2". Quick look traps and restores focus, as dialogs do. Colour is never the only signal (proposed = dashed + word, risky = icon + word).
- Drag has the keyboard alternative above. axe-core runs on the route with zero serious or critical findings (12 §10).

### 11.8 States

| State | Copy and behaviour |
|---|---|
| Loading | Skeleton rows and cells of real geometry. Thumbnails show the kind icon until ready. |
| Files not prepared yet | `pending` notice: "Files: 62% prepared. Older attachments are still being read." Leaves without a hash are shown by name and size, with no dedup and no preview. |
| No tags yet | The Tags root says "Nothing is labelled yet. Tag messages with `l`, or connect an agent in Settings › Connections." and offers `All files` and `People`. |
| Empty directory | "No files match these filters here. Remove 'has:pdf' to see 37 files." with the relaxed query and its count. |
| Preview failed | A card naming the reason ("Too large to preview, 84 MB", "This PDF is password protected", "Could not read this file") and download. Never a blank pane. |
| IMAP unreachable | "Can't reach the mail server. Retrying in 10 s. [Retry now]". Thumbnails and Text still show (stored). Preview of originals needs the server. |
| AI offline | AI affordances hidden, one status chip (12 §8). The browser does not depend on AI. |
| Removed from server | Greyed, with the date, labels kept, no download. |
| Error | Name what failed and the fix (12 §8). |

## 12. Performance and acceptance

### 12.1 Targets

To be measured on the 100,000-message seeded mailbox (`task seed:load`) after `VACUUM ANALYZE`, as SCALE-1. They are targets, not results.

| Measure | Target |
|---|---|
| Directory listing (children, counts, first 100 leaves), unfiltered | p95 < 150 ms |
| Same with a keyword and two file filters | p95 < 300 ms |
| Tree pane, 5,000 tags, root level and one expanded branch | p95 < 200 ms |
| File facets (`/files/stats`) | p95 < 300 ms |
| Thumbnail from store | p95 < 50 ms per request, 304 revalidation < 20 ms |
| Thumbnails generated | ≥ 5 per second per worker for images, ≥ 2 per second for PDFs, measured on the M1 Pro dev setup |
| Backfill of the file pass at 20,000 messages with attachments | finishes overnight, and never delays a first sync or the OCR queue (its own queue, lower priority) |
| Preview first paint, file ≤ 2 MB, in the disk cache | p95 < 1.0 s. Cold (IMAP fetch) p95 < 2.5 s on the dev stack. |
| Memory | Image decode bounded by the 40-megapixel cap and 2 concurrent jobs; worker RSS growth under 500 MB for a 1,000-file batch; web pod RSS growth under 100 MB while streaming a 50 MB file |
| Bulk label of 20,000 files through a query selection | < 10 s wall clock and exact undo (as TAG-6) |
| Scroll | 60 fps with 10,000 leaves (virtualised) |

### 12.2 Acceptance (per slice, section 15, plus these across all)

- Ignored mail never produces a file, a count, a thumbnail or a preview. Ignoring a message removes its files in the next refresh, and a file with another visible instance stays.
- One user cannot fetch another's thumbnail, preview, text, context or download, by file id, by message id or by cursor (isolation test generated from the OpenAPI route list, 14 §5).
- The same file carried by 7 messages is one leaf with `copies: 7`, in every directory its instances qualify for, with no duplicated bytes or renditions.
- A message with three labels shows its files in three directories, and the parent counts them once.
- A token restricted to a lens cannot label, list or probe a file outside it.
- Agent writes arrive `proposed`, are invisible in normal browsing, and appear under `~pending` with provenance. Approving 1,000 is one action, undoable, and reflected within 2 s.
- Every preview kind fails to a card, never a blank pane, and never executes content.
- Keyboard-only walkthrough: pick a root, descend three levels, preview a PDF, show its message, return with `Esc` to the same file, label it, undo.
- Rename of a subtree with merge is previewed, applied and undone exactly, and a stale agent path resolves through the alias.
- A cache drop followed by a re-sync restores labels on files (by `stable_key` and `file_id`).

## 13. Conflicts with existing decisions and spec text

| Where | Conflict | Proposed resolution |
|---|---|---|
| 12 §5 and MAIL-7: "never `allow-scripts`", asserted by a CI test | The PDF preview host needs `allow-scripts`. | The dangerous combination is scripts plus same-origin. The host has no `allow-same-origin`. Rewrite the test as in 6.3 (two constants, two invariants). Needs the user's agreement (FB-8). |
| OPS-3: every response `X-Frame-Options: DENY`, app CSP `default-src 'none'` with no `frame-src`, `media-src`, `worker-src` | A framed host, media and a worker are blocked. | Add `frame-src 'self'`, `media-src 'self'`, `worker-src blob:` to the **app page** CSP only. The host route alone answers `X-Frame-Options: SAMEORIGIN` and `frame-ancestors 'self'`. Every other route and the default stay as OPS-3. `connect-src 'self'` and `img-src 'self' data:` are enough for thumbnails and images. No `blob:` in `img-src` for the app page. |
| TAG-1: a tag name is 1 to 64 characters | A path such as `Clients/Acme/Invoices/2025/Q1` is tight. | Raise the total to 128, 40 per segment, depth 6. This is an API schema change (`maxLength`) and a constant, not a migration. FB-17. |
| 03 §4 and 06 §1: tags "nest for display only", "filtering is flat" | Hierarchy becomes first class for browsing. | `tag:Clients/*` semantics are unchanged (exact name, or the branch). The wording "for display only" is replaced by "hierarchical, by name". |
| 10 §5 `tag_messages` takes `ids[]`, `add[]`, `remove[]` | Needs `create_missing`, `rationale`, `confidence`, `dry_run` and a `proposed` default. | Extend before P4 ships (section 16). Otherwise the first agent writes have no provenance. |
| G-35: `organize:write` is the write scope | It now means "may **propose**". Accepting stays with the signed-in user. | A clarification, not a reversal. Add one sentence to 10 §4. |
| 06 §7: attachment shelf | Superseded by this chapter. | Mark 06 §7 "see 15". 20 P3 drops the shelf. |
| 05 §1: `attachment:` is listed | It is refused today ("not built") and becomes built by FB-12. | Built in slice 1 or 2. |
| 09 §1: "Attachments zip … deduped by hash" | Needs `file_id`, which does not exist yet. | Delivered by slice 0. |
| IGN-13 (hidden counts only in the Ignored view) | The browser must not reveal hidden files either. | No conflict: directory counts use the same visibility predicate. The Ignored view has no file browser in slice 1 to 3. |
| G-13 (raw source cache, 2 GB LRU) | Not built. | This chapter builds a per-user **attachment** disk cache (6.4) and leaves the raw cache to its own phase. They may later share code. |
| 20 v1 cut line (G-44) | Slice 1 inside v1 moves the line. | Decision for the user (open question 1). |

## 14. Test plan

| Level | What |
|---|---|
| **Unit** | Path provider `Children` and `Predicate` for each root, including implicit ancestors, a tag at an ancestor name, `~` pseudo directories and collisions. Percent-encoding round trips with spaces, accents, RTL, emoji, a 200-character segment. Label name validation (NFC, bidi, zero-width, `..`, reserved prefixes, look-alikes). Effective label union with `inherited`. Noise flag. Type sniffing table. |
| **Planner** | Golden SQL for `compileFiles` with message-level and file-level terms, top-level versus inside OR. The visibility predicate is removed in a mutation and the tests fail (IGN-7 style). `tag:?` and `proposed` predicate removed in a mutation and the tests fail. |
| **Contract** | The listing against the real Dovecot stack: a message carried in two folders, a tombstone, a UIDVALIDITY reset, a moved message keeps its file labels. |
| **Isolation** | For every new route and MCP tool: user A presents B's `file_id`, message id, cursor, thumbnail, preview, text and download links, and must get 404. The per-user disk cache is checked: two users with the same file bytes get two cache entries and no cross-read. |
| **Ignore** | A file whose only instance is ignored is absent from list, tree, stats, thumbnail, preview and `file:` search. Restoring brings it back. A file with one ignored and one visible instance stays, and context lists only the visible one. |
| **Hostile-file corpus** (`testdata/corpus/files/`) | PDF: JavaScript, launch actions, embedded files, forms, encrypted, 10,000 pages, a malformed xref, a known-bad font. Images: 60,000 by 60,000 px declared, a decompression bomb, polyglots (GIF plus JS), EXIF with GPS, truncated, animated. OOXML and ODF: zip bomb, XXE in XML, 100,000 sheets, a macro-enabled file. ZIP: traversal names, symlinks, 1M entries, nested archive, encrypted. HTML and SVG with script, `onload`, `foreignObject`, remote images, CSS exfiltration. ICS and vCard with huge fields and 100,000 events. Text with NUL, invalid UTF-8, RTL overrides. A file named `x.pdf` that is an executable. A filename 5,000 characters long with control characters. **Pass condition:** no script runs (a canary in the test page), no request leaves the page to any host other than this origin, the worker stays under its limits, and the result is a card, never a crash. |
| **Preview host** | A test that the host frame's sandbox is exactly `allow-scripts`, that it has no `allow-same-origin`, that `document.cookie` and `localStorage` access throw inside it, that a `fetch` to the app from inside fails, and that the CI guard of MAIL-7 (rewritten) passes. |
| **Prompt injection (MCP)** | A corpus of filenames and attachment texts containing instructions, and a fake agent that obeys any instruction it sees in a non-`untrusted` field. The wrapper test fails if any attacker string appears outside the `untrusted` object, or if a filename is returned unstripped. Label writes from content are impossible by construction and a test asserts the write path takes only arguments. |
| **Safety rules** | Label explosion caps, `create_missing`, depth and length, reserved namespaces, a token that tries to remove a user's label (403), a restricted token probing a file id outside its lens (404 and counts in scope only), rate limits. |
| **Bulk and undo** | File-level batches: apply, undo, drift, exact restoration of `attachment_tags`. Accept and reject batches restore previous `status`. 20,000-file selection timing. |
| **Rename and merge** | Preview counts, apply, undo restores exactly, alias resolves an old path, merge keeps the `accepted` row over the `proposed` one. |
| **Performance** | k6 and `task test:scale` on the 100,000-message mailbox for the targets of 12.1. Thumbnail throughput. Worker memory under the hostile corpus. |
| **Frontend** | Vitest for the tree, list, grid, selection, staging tray and URL round trip. Playwright for the end-to-end loop (fake agent proposes, user approves, browses, previews, shows the message, returns). axe-core on the route. Keyboard-only walkthrough as a scripted test. A mobile-width run. |
| **Backfill** | A mailbox indexed before slice 0 gets hashed with no change to `attachment_text` or OCR results, and the search quality gate (05 §8) is rerun with no regression, because the file pass must not touch the vectors. |

## 15. Phasing inside the feature

| Slice | Content | Needs | Size |
|---|---|---|---|
| **0. Data prerequisites** | `files`, `attachments.file_id`, sniffing, hashing in the text pass, backfill job, `file_texts`, tombstone cleanup. Provenance columns and `status` on `content_tags`, the visibility predicate for tags, the extended `activity.kind`. The provenance part must land **with or before P4**, so that the first `tag_messages` call from a token already records the actor (section 16). | Text pass (built) | S |
| **1. Thin slice, useful right after P4** | Routes `/f/…`. Roots **Tags** and **People** and **All files**. **List view** only. Tree pane. Scope bar reused. Inline preview for **images (native), PDF (pdf.js in the host), text/code/JSON/CSV**, the Text tab, download. Details and Messages tabs, **Show message** (sheet), **Show conversation**, `file:` search. Message-level and file-level labels. Bulk label with the staging tray, undo, `l` picker. `~unlabelled` and `~pending` with approve and reject. Hide-trivial chip. The MCP tools of section 16 (they are P4's, this slice consumes them). | Slice 0, P4, spikes S1 | M |
| **2. Grid and more roots** | Thumbnails (worker job, store, revalidation), grid view, text cards, Miller columns, roots Folder, Date, Type, Flatten, "Show empty". HEIC and TIFF if spike S2 passes. Drag to label (file and message level), rename and merge of subtrees, aliases. Label `description`. | Slice 1 | M |
| **3. Office and data previews** | DOCX, XLSX, PPTX reading views, ICS and vCard cards, ZIP listing, nested EML in the reader, `attachment:` search, `.eml` leaves for messages without attachments, audio and video. | Slice 1 (host and model pipeline) | M |
| **4. Highlight and OCR overlay** | Word boxes from OCR, overlay on pictures and scanned PDFs, search-term highlight in PDFs, "read again with OCR". | Slice 2 and OCR job change | S |
| **5. Fidelity and relationships** | LibreOffice sidecar, nested attachments promoted to leaves (`attachments.parent`), By category (P6), By case, relationship graph of files to people, repeat-copies auto-label rule, a second grouping level ("then group by"). | P6, P3 cases | M to L |

Slice 1 is deliberately view-heavy and render-light: no thumbnails, no worker rendering beyond what the file pass does, and only three preview families. It answers "did the agent label my invoices correctly" with real previews, which is the whole point of building after P4.

**Spikes** (each a day or two, before the slice that needs it): **S1** pdf.js in an opaque-origin frame (script and worker loading, `postMessage` of a transferred buffer, find highlights, memory on a 200-page PDF). **S2** HEIC and AVIF decode under wazero, with memory and time limits, or the worker-image fallback. **S3** the per-user disk cache and range requests from IMAP-fetched bytes.

## 16. What P4 (MCP) must provide

Because the browser is built after P4, the review loop only works if P4 already writes **proposals with provenance** and already lets an agent see attachments and labels. The following are requirements on P4, with the scope each needs.

| Tool | Scope | Input (summary) | Output and notes |
|---|---|---|---|
| `search_messages` (exists) | `mail:search` | `query` accepts the new file-level terms | Items carry `attachments[]` with `file_id`, name (untrusted), kind, size, and `tags[]` with `status`. |
| **`search_attachments`** | `mail:search` + `mail:attachments` | `query`, `group: none\|file`, `limit ≤ 100`, `cursor`, `include_proposed` | Files: `file_id`, display name, `also_named`, kind, size, `copies`, source message ids (at most 5), labels with provenance. Names inside `untrusted`. Restrictions AND-ed. |
| **`get_attachment_text`** | `mail:attachments` | `file_id`, `max_chars ≤ 64000` | Extracted or OCR text, `source`, `truncated`, inside the untrusted wrapper. The cheapest way for an agent to classify a file. |
| `get_attachment` (exists) | `mail:attachments` | `file_id` or (`message_id`, `part`) | A resource link `frk://file/{file_id}`. Size cap. Never inline bytes above the cap. |
| `get_message` (exists) | `mail:read` | as now | Attachments entries gain `file_id` and labels. |
| **`list_tags`** | `mail:search` | `prefix?`, `depth?`, `query?`, `include_proposed?` | The tree: path, `description`, count of messages and of files (for `query` when given), `pending`, `created_by`. Labels created by other agents flagged as such. This is the "list_labels with counts" the workflow needs. |
| **`create_tag`** | `organize:write` | `path`, `description?`, `color?` | Validated by the rules of 8.6. Rate limited. Lands `accepted` only under `_agent/`, otherwise created empty (a tag with no links has no effect until applied and proposed). |
| `tag_messages` (exists, extended) | `organize:write` | `ids[]` or `query` + `dry_run`, `add[]`, `remove[]`, `create_missing=false`, `rationale?`, `confidence?` | Writes `status=proposed`, `actor_kind=token`, token name. Returns counts changed and the batch id. `remove` only affects the caller's own proposals. |
| **`tag_attachments`** | `organize:write` | `file_ids[]` with `scope_query?` (or `message_ids[]`), `add[]`, `remove[]`, same options | Instance-level writes inside the token's restricted scope. Returns in-scope instance counts only. |
| **`tag_feedback`** | `organize:write` | `since?`, `limit` | For this token's proposals: accepted, rejected and pending counts, a few rejected examples (label, file kind, reason when the user gave one). Lets an agent improve without a training loop (07 §8). |
| `facet_counts` (exists) | `mail:search` | extra facets `kind`, `ext`, `year`, `sender` over attachments | Counts for the scope. |
| `export` (exists) | `mail:export` | `kind: attachments-zip` | Uses slice 0's `file_id`. |

P4 must also: (1) add the provenance and `status` columns (slice 0) **before** `tag_messages` ships, (2) make `organize:write` mean "may propose" in the token UI text, (3) add the `untrusted` wrapper to filenames and attachment text, (4) show label writes in the token activity log, (5) enforce the safety list of 8.6 in the tool layer, not in the prompt.

If P4 ships earlier than slice 0, the minimum is: `search_messages` with `attachments[]`, `list_tags`, `tag_messages` writing `source='mcp'` with the token name in `rationale`-style provenance to be migrated later. That works, but it creates rows with no confidence and no review state, which is why slice 0's provenance part is best folded into P4 itself.

## 17. Decisions (proposed)

Same form as 31: question, options, recommendation, why.

| Ref | Question | Options considered | Recommendation and why |
|---|---|---|---|
| FB-1 | Are "labels" the existing tags? | (a) the existing tags, hierarchy by `/`; (b) a new label table; (c) ltree labels | **(a).** The hierarchy, `tag:Clients/*`, colours, bulk, undo, `source='mcp'` and re-link by stable key already exist. A second table would mean two vocabularies and a migration. |
| FB-2 | How do tags and P6 categories relate? | (a) one system; (b) two systems, no bridge; (c) two systems, explicit one-way bridge | **(c).** Categories are an AI-modelled taxonomy with review and confidence for reports. Tags are the filing layer. The browser shows both as roots. A "copy branch to tags" is user-triggered, never automatic. |
| FB-3 | Message-level or attachment-level labels? | (a) message only; (b) attachment only; (c) both, one namespace | **(c).** Message labels keep working and are inherited by default. File labels are written per instance `(content_id, file_id)` and read per file, which keeps MCP restrictions, ignore and tombstones correct. A global hash label would leak across restrictions. |
| FB-4 | What is a file's identity? | (a) `(content_id, idx)`; (b) SHA-256 of bytes; (c) the filename | **(b),** shown as `f_` plus 26 characters. Content-defined, so it survives moves and a cache drop. `idx` already shifted once (ATT-6). |
| FB-5 | What provenance do labels carry? | (a) `source` only; (b) a separate event log; (c) columns on the link rows | **(c).** Actor, name at the time, model, confidence, rationale, status, batch, decision. One query answers "who applied this". The existing `source` stays for compatibility. |
| FB-6 | How do agent labels enter? | (a) straight in; (b) `proposed` until a person accepts; (c) per-token choice | **(b) by default, (c) as an opt-in `auto_accept`** (off). Matches "AI proposes, people dispose" (00 §4.4) and the amber rule of 12 §1.1. Accepting is never available to tokens. |
| FB-7 | Agent safety limits | (a) trust the prompt; (b) enforce in the tool layer | **(b).** Caps, validation, `create_missing`, own-proposals-only removal, reserved namespaces, wrapper, scope-only counts (8.6). Prompt injection cannot be solved in a prompt. |
| FB-8 | How is the PDF rendered in the browser? | (a) pdf.js in the page; (b) pdf.js in a sandboxed opaque-origin host; (c) server page images only; (d) browser's native PDF viewer in an iframe | **(b).** pdf.js has had code-execution bugs, so it gets no cookies and no origin. (c) is simpler to secure but has no selection or find and needs the worker for every page. (d) needs `object-src`/`frame-src` changes and gives no control. Conflicts with MAIL-7 as worded (section 13). |
| FB-9 | Office documents | (a) LibreOffice first; (b) Go reading views first, LibreOffice later and optional | **(b).** The Go readers exist (ATT-2). LibreOffice is a 500 MB sidecar and a large attack surface, and a reading view answers the labelling question. Off by default when added. |
| FB-10 | Where do renditions live? | (a) disk in the worker; (b) disk in the web pod; (c) the user's database | **(c)** for renditions (web and worker share no disk, DEPLOY-1), plus a **per-user, disposable disk cache in the web pod** for originals. |
| FB-11 | How are thumbnails made? | (a) in the browser; (b) in the worker and stored; (c) on demand in the web pod | **(b).** The web image has no `pdftoppm`. The worker has the tools and the limits. The client-drawn text card covers documents for free. |
| FB-12 | File search on attachment text | (a) a second full-text index on `file_texts`; (b) two steps over the existing vectors | **(b).** Candidates from the `D`-weight of the existing vectors, confirmed per file. No index duplication (LANG-1 already triples the vectors). Revisit if a measurement asks. |
| FB-13 | How does Ignore apply to files? | (a) filter at the UI; (b) the planner | **(b).** A file is visible only if one instance is visible, for lists, counts, thumbnails, previews and downloads. One predicate, tested by mutation (IGN-7). |
| FB-14 | Tombstoned files | (a) delete the rows; (b) keep metadata and labels, delete bytes and renditions | **(b).** G-17. Labels survive, the drive shows what was there. |
| FB-15 | Renaming and moving label subtrees | (a) by hand, tag by tag; (b) one human operation with preview and stored inverse | **(b).** Links point at `tag_id`, so a rename is cheap. Merge moves rows. Undo is exact (TAG-4 spirit). |
| FB-16 | Stale agent paths after a rename | (a) recreate silently; (b) refuse; (c) alias for 30 days | **(c).** The agent gets the renamed label and a warning, and the tree does not grow a duplicate. |
| FB-17 | Label name limits | (a) keep 64; (b) 128 total, 40 per segment, depth 6 | **(b).** Real paths do not fit in 64. Touches TAG-1. Bounded so agents cannot build absurd trees. |
| FB-18 | Roots in the first slice | (a) all; (b) Tags, People, All files | **(b).** The roots that matter for the agent loop. Folder, Date and Type are cheap providers added in slice 2. |
| FB-19 | Show messages without attachments | (a) never; (b) opt-in `.eml` leaves | **(b),** default off. It keeps the screen a file browser and still lets the user file whole mail. |
| FB-20 | Hiding noise | (a) show everything; (b) hide trivial and repeated images by default, with a visible chip | **(b).** Outlook signature images would dominate. The chip keeps it honest (00 §4.3). |
| FB-21 | Where does the browser's state live? | (a) in memory; (b) in the URL | **(b).** Root, path, `q`, view, selection and message are in the address (12 §9, UI-4). Links survive reindex for files and directories. |
| FB-22 | Phase and v1 line | (a) after v1; (b) P4b with slice 1 in v1 | **(b).** Slice 1 is the review surface for MCP writes and reuses most of the app. Needs the user's decision because it moves G-44's line. |

## 18. Open questions for the user

1. **v1 line.** Put slice 1 of the file browser (Tags, People, list view, image/PDF/text preview, review of proposed labels) inside v1, after P4? Recommended: yes, because without it agent-applied labels have no review surface.
2. **Word.** Keep "tag" in the UI and say "label" only in this spec, or change user-facing copy to "label" everywhere? Recommended: keep "tag" for now, accept `label:` as a query alias, and decide on copy after you have used the browser.
3. **Agent writes.** Should agent labels always be `proposed` until you accept them, with `auto_accept` as an opt-in per token? Recommended: yes, default proposed.
4. **Inheritance.** Should the Tags root show a file under the labels of its message by default (inherited), or only under labels put on the file itself? Recommended: inherited on, with a toggle.
5. **PDF in a sandboxed frame.** Is adding pdf.js, in an opaque-origin `allow-scripts` frame and one narrowed CSP and frame header for that route, acceptable, given it rewrites the MAIL-7 test? Recommended: yes. The alternative is server-rendered page images with no selection or find.
6. **Office and HEIC.** Are reading views for Office (no faithful layout) and a "no HEIC unless a pure-Go decoder passes the spike" enough until you need more? Recommended: yes, and add LibreOffice only if you find yourself downloading documents just to read them.
