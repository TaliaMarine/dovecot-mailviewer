# 09 — Export

## 1. Formats

| Format | Unit | Notes |
|---|---|---|
| **EML** (RFC 5322) | message | Byte-exact raw from IMAP (`BODY.PEEK[]`), never re-serialized |
| **MBOX** (mboxrd) | selection, search, lens, case (no whole-mailbox export, G-32) | `From ` line escaping per mboxrd, with a `.mbox` + `.json` manifest option. Streamed, so the server never holds it in memory |
| **Maildir zip** | selection, search, lens, case (G-32) | One directory per folder, each with `cur/`, `new/` and `tmp/`; flags in the filename info (`:2,FS`); unread, unflagged mail in `new/` (EXP-7) |
| **PDF** | message, selection (a bundle), later thread, case, report | A text rendering, see §2 and EXP-9 |
| **ZIP of EML** | selection | `YYYY-MM-DD_from_subject.eml` naming, collision-safe |
| **Attachments zip** | selection, attachment shelf | Deduped by hash, with an optional folder per message; `_index.csv` lists every attachment, files over 20 MB and inline pictures are left out (EXP-8) |
| **CSV / XLSX / JSON** | metadata of a selection | Configurable columns: date, from, to, subject, mailbox, tags, categories, entities, size, message-id, link |
| **HTML archive** (creative) | case | A static, offline-browsable mini-site: index, threads, attachments, search via a bundled JSON index |

## 2. PDF rendering

> **Built in P3 (EXP-9):** a pure-Go text rendering (cover, contents with links, bookmarks, page numbers, attachments listed with SHA-256), at most 500 messages. The production image has no Chromium, so the pipeline below (chromedp, HTML, images, redaction, PDF/A, watermark, thread and compact layouts) is not built; it is what would come back if a renderer can run beside the app.

- **Pipeline:** sanitized HTML (04 §5) goes into a print template (Go `html/template`) with a header block (From/To/Cc/Date/Subject, optional Message-ID and auth results), inline `cid:` images resolved and embedded as data URIs, remote images **excluded by default** (or included via the proxy if the user loaded them), and attachments either listed or **appended** (PDF attachments merged, images rendered, others listed with hash).
- **Engine:** chromedp → headless Chromium `Page.printToPDF` with JavaScript disabled, the network blocked (request interception allows only `data:`), a 30 s per document timeout, a fresh browser context per job, and a memory cap. Gotenberg is the alternative backend (`export.pdf.engine: gotenberg`).
- **Layouts:** *Single message*, *Thread (chronological, quotes collapsed)*, *Bundle with cover page + table of contents + page numbers + per-message bookmarks*, *Compact list (one line per message)*.
- **Redaction (creative):** pre-render redaction of entity kinds (IBAN, phone, email addresses except participants, amounts) or AI-detected PII. The redaction is real (text removed before rendering), not a black overlay.
- **PDF/A-2b** output optional (G-31) for archival.
- Watermark/footer: "Exported by {user} on {date} · {n} of {total}". Configurable by admin. The user can turn it off unless admin enforces it.

## 3. Jobs and delivery

- Small exports (< 50 messages / 25 MB) are streamed synchronously. Larger ones become River jobs with progress over SSE and a notification when done.
- Files go to a per-user directory under `export.dir`, opened with **`os.Root`** so no path can escape it, or to an S3-compatible bucket (optional). They expire after `export.ttl` (default 72 h) and are downloaded through a signed, single-user URL.
- Exports are always scoped to a search, lens, case or selection. No one-click whole-mailbox export (G-32).
- Limits: per-user concurrent jobs (2), max messages per job (admin config, default 50k), rate limits.
- Every export is audit-logged with its scope query and count.

## 4. Chain of custody (planned for P9, G-33; for the investigator persona)

For case exports, the bundle can include a `manifest.json` that is detached-signed with an Ed25519 instance key:
- for each message: stable key, Message-ID, IMAP mailbox/UIDVALIDITY/UID at export time, SHA-256 of the raw bytes, and export timestamp;
- the case description, notes and who exported it.

`frk verify-export bundle.zip` checks the hashes and the signature. This doesn't replace a legal hold system, but it makes exports **tamper-evident**.
