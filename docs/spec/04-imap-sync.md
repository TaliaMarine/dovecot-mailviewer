# 04 — IMAP access and the sync engine

## 1. Goals

- New mail shows up in under 5 s. Flag changes made in other clients show up in under 5 s for the selected mailbox and under 60 s for the others.
- Initial sync of a large mailbox is resumable, prioritized (newest first), and the user can work during it (progressive availability).
- Dovecot must never be overloaded. A per-user and per-instance connection budget is enforced.

## 2. Connection management (`internal/imap/pool`)

- **Library:** `github.com/emersion/go-imap/v2` (`imapclient`) plus `go-message` and `go-sasl` (see 01-architecture §stack for the version and status caveats).
- One **pool per user**:
  - 1 *interactive* connection for UI-driven FETCH/SEARCH, opened on demand and closed after 5 min idle.
  - 1 *watcher* connection that keeps IDLE on INBOX, or uses `NOTIFY` (RFC 5465) for all mailboxes if Dovecot advertises it. That avoids one IDLE per mailbox.
  - Up to N *sync* connections (default 2) for bulk fetch.
- Global caps: `imap.max_connections` (default 400) and `imap.max_per_user` (default 4). Dovecot's `mail_max_userip_connections` must be set higher than the per-user cap, and `imap.max_per_user` must be validated against it at startup through the doveadm config read when it's available.
- **Pool hygiene** (lessons from oxi/Rav): throw away a connection after any protocol error or partial response. `NOOP` before reusing one that has been idle more than 10 s. **Never send `CLOSE`**, because it silently expunges `\Deleted` messages; use `UNSELECT`. Cap *concurrent connection attempts* per user at 2 and per instance at 32, so a burst (bulk action, mass re-login after a restart) can't storm Dovecot or exhaust memory. Reconnect with jittered exponential backoff (1 s → 60 s).
- **Folder etag:** `md5(MESSAGES, UIDNEXT, UIDVALIDITY, UNSEEN, HIGHESTMODSEQ)` from `STATUS`. If it hasn't changed, the mailbox is skipped without EXAMINE, which makes the 2-minute poll fallback almost free.
- TLS required (IMAPS or STARTTLS). Optional client CA pinning. Also supports `imap://` to a Dovecot in the same pod/network with `insecure_local: true`.
- Capabilities are probed once per login and cached. Required: `IMAP4rev1`, `UIDPLUS`, `ESEARCH`, `SORT`, `SPECIAL-USE`, `CONDSTORE`. Preferred: `QRESYNC`, `NOTIFY`, `LIST-STATUS`, `BINARY`, `MOVE`, `THREAD=REFERENCES`, `METADATA`, `SEARCH=FUZZY` (fts). The app degrades when a capability is missing and shows a warning in admin diagnostics.

## 3. Sync algorithm (per user)

```
┌─ discover ─┐  LIST "" "*" RETURN (SPECIAL-USE STATUS (MESSAGES UIDNEXT UIDVALIDITY HIGHESTMODSEQ UNSEEN))
│            │  → upsert mailboxes, detect deleted/renamed (rename heuristic: same UIDVALIDITY+counts)
└─────┬──────┘
      ▼   for each mailbox, priority: INBOX > Sent > recently active > others; Junk/Trash configurable
┌─ reconcile ┐  if UIDVALIDITY changed → mark all locations of mailbox stale, full resync of mailbox
│            │  else if QRESYNC and client supports it (see note): EXAMINE mbox (QRESYNC (uidvalidity modseq known-uids))
│            │       → VANISHED (EARLIER) + FETCH FLAGS changes since modseq
│            │  else if CONDSTORE: UID FETCH 1:* (FLAGS) (CHANGEDSINCE modseq) + UID SEARCH ALL diff for expunges
│            │  else: UID FETCH 1:* FLAGS (chunked) full diff
└─────┬──────┘
      ▼
┌─ fetch new ┐  UID range > last known, newest first, in batches of 200:
│            │  UID FETCH (UID FLAGS INTERNALDATE RFC822.SIZE ENVELOPE BODYSTRUCTURE
│            │             BODY.PEEK[HEADER.FIELDS (Message-ID References In-Reply-To List-Id List-Unsubscribe
│            │                 Auto-Submitted Precedence X-Mailer Authentication-Results Content-Language ...)])
│            │  → "metadata ready" (message visible in list immediately)
└─────┬──────┘
      ▼   second pass, lower priority, bounded bytes/s:
┌─ fetch text┐  BODY.PEEK[TEXT parts] or BINARY.PEEK for text/* parts (skip > max size), attachments only if
│            │  attachment text extraction (pdf/docx/xlsx/txt, size-capped; OCR for scanned PDFs and images, G-18, in a separate rate-limited job)
│            │  → content hash, dedupe, text extraction, tsv, snippet, lang, rollups
│            │  → enqueue AI pipelines (05/07) with priority by recency
└─────┬──────┘
      ▼
   watch: IDLE/NOTIFY → on EXISTS/EXPUNGE/FETCH → targeted incremental reconcile of that mailbox
   fallback poll: every 2 min for non-watched mailboxes using STATUS (HIGHESTMODSEQ) diff
```

- **As built (2026-12-06), metadata pass:** `internal/syncer`, described in docs/ops/sync.md. It differs from the sketch above in one way that matters: there are no per-mailbox checkpoints. A pass compares the server's UID list with the index's and fetches the difference, so it can be stopped, repeated or run twice without harm. The text pass, threading, the watcher and moves as a concept are not built yet.
- **QRESYNC note (Nov 2026):** `go-imap/v2` is at `v2.0.0-beta.9`, and client-side QRESYNC is an open PR (emersion/go-imap#757). Phase 2 ships the **CONDSTORE path**: `CHANGEDSINCE` for flags, plus `UID SEARCH RETURN (ALL)` through ESEARCH, which gives a compact UID-set diff for expunges and stays cheap even at 100k UIDs. QRESYNC sits behind an interface (`Reconciler`), so it can be added when the PR lands, or through a small vendored patch. See G-14.
- **Hashing:** the content key is the SHA-256 of the full raw message when it's available. In metadata-only mode a provisional key `sha256(Message-ID|Date|From|size)` is used and upgraded later, and annotations follow the upgrade.
- **Moves:** if the same content shows up in a new location while an old location vanishes in the same reconcile window, it's a *move*. The content and its annotations are kept and no AI is redone.
- **Threading:** JWZ algorithm over `Message-ID`/`In-Reply-To`/`References`, with a subject_norm fallback inside a 30-day window. It is computed in the app across all mailboxes, so Sent messages join their threads. Dovecot `THREAD` is not used, because it is per-mailbox.
- **Checkpointing:** per mailbox `(uidvalidity, highest_modseq, last_uid_metadata, last_uid_text)`. Workers are River jobs keyed by `user:mailbox` with uniqueness, so they are safe to kill and restart.
- **Backpressure:** sync jobs have priority levels. A user actively in the UI is promoted. Bulk initial syncs of other users yield.
- **Exclusions:** each user can exclude mailboxes from caching or AI (e.g. `Private`, `Junk`). Excluded mailboxes are still browsable live through IMAP.

## 4. Live-through mode (before or without cache)

Every read API has an IMAP path:
- Before a mailbox is synced, the list comes from `SORT (REVERSE ARRIVAL)` plus `FETCH ENVELOPE` paging.
- Search falls back to IMAP `SEARCH` (`SEARCH=FUZZY` if Dovecot has fts-flatcurve) and is marked "partial results: index still building (62%)".
- Opening a message always fetches the raw source from IMAP if `raw_cached = false`, then caches it according to the raw-cache policy (G-13).

## 5. MIME processing (`internal/mail`)

- Parser: `go-message/mail`, with a charset fallback chain (declared charset → `chardet` → windows-1252). Broken encodings must never fail a message. Store what can be decoded and flag `parse_warnings`.
- HTML → text: `html-to-markdown`-style conversion that keeps links and tables (needed for AI quality). Quote and signature stripping is a heuristic library ported from talon-like rules, with English patterns.
- **Sanitization:** the server sanitizes with `bluemonday` (strict UGC policy plus email extras: tables, inline styles filtered through a CSS property whitelist). The client renders in a sandboxed iframe (see 12-frontend §reader). Remote content goes through an image proxy (§6).
- Calendar invites (`text/calendar`) are parsed into a structured card (read-only).
- S/MIME/PGP: signatures are verified and shown when possible (phase 9). Encrypted bodies show "Encrypted message, not indexed".
- TNEF (`winmail.dat`) is unpacked.

## 6. Remote content proxy

`/api/v1/proxy/image?t=<sealed token>` lets the browser load remote images without exposing the user's IP, strips cookies and the referrer, refuses private/loopback IP ranges after DNS resolution (SSRF guard), caps size and caches privately for ten minutes. It is off per message until the user clicks "Load images", which can be remembered per sender. Known tracking pixels (1×1, known tracker domains) are blocked and counted ("3 trackers blocked").

**As built (2026-12-06).** The token is sealed with the master key (AES-GCM) and names the image URL, the user it was made for and a 30-minute expiry, so the browser never sees the sender's URL and a link cannot be used by anyone else or forged to point elsewhere. The guard (`internal/netguard`) resolves the host once, requires every answer to be public, dials that checked address (no second lookup to rebind), allows only ports 80 and 443, ignores proxy environment variables, and re-applies all of this on each of at most three redirects. `internal/imgproxy` accepts only what `http.DetectContentType` calls PNG, JPEG, GIF or WebP, caps the body at 5 MiB after decompression, and allows 6 fetches at once per user. The message frame's CSP gains exactly one image source, this origin's proxy path, and only for a message the server proxied. Known tracker domains are not yet listed or counted.

## 7. Read-only against IMAP (G-03)

The app never changes mail on the server. There are no writes at all, in any phase:

- Mailboxes are opened with **`EXAMINE`**, not `SELECT`. The server then refuses any state change for that session. This is enforced by the protocol, not just by app code.
- Fetches use `BODY.PEEK` and `BINARY.PEEK`, so reading never sets `\Seen` on the server.
- The IMAP client package exposes no `STORE`, `COPY`, `MOVE`, `APPEND`, `EXPUNGE` or `CREATE`/`DELETE`/`RENAME` methods. A CI check fails the build if one appears (grep-based guard).
- Caveat: the app logs in as the user, who has full rights, so the protocol guarantee depends on always using `EXAMINE`. The guard test covers that.
- **The guard as built** (`internal/imap/guard_test.go`, run by `task guard` and so by `task lint`): it parses the Go source, not greps it. (1) Only `internal/imap` and the dev seeder import the IMAP client, and nothing in the server imports the seeder. (2) Every command sent through the client is on an allowlist of reads (login, list, select, sort, fetch, search, status); write commands are named in a never-list. (3) Every `Select` must carry `ReadOnly: true`. (4) Every body or binary section request must carry `Peek: true`. The guard also tests itself against bad snippets, so each rule is known to fire, and each was checked against the real source by breaking it.
- **The server's configuration is part of the guarantee.** A Dovecot with `mailbox_auto = create` creates any folder a client merely opens, so even a perfectly read-only client changes the mailbox. The dev config must not set it, and `TestOpeningAFolderThatDoesNotExistCreatesNothing` fails if it does. Document this for operators.
- Read state, tags, cases and rules live in the app only (G-03, G-03a). Until the per-user databases arrive (P2), the list shows the server's own `\Seen` flag, unchanged.
- Mail moved or deleted by the user in another client arrives through the normal reconcile, as a move or tombstone (§3 and 03 §3).
