# 06 — Organizing without filing: tags, bundles, rules, cases, correspondents

## 1. Tags (multi-dimensional, zero duplication)

- A message (content) can carry any number of tags, such as `#Q4-Budget`, `#Legal` and `#Action-Required` together.
- Tags can **nest for display** (`Clients/Acme`), but filtering is flat unless the query uses `tag:Clients/*`.
- **Stays in the app.** Tags are never written to IMAP (G-03). Other clients still see the mail, but not these tags. Keywords that another client sets are imported as read-only tags (`source=imap`), so existing Thunderbird labels show up here.
- Tagging is optimistic in the UI (applied instantly), persisted in a transaction, and undoable for 30 s via toast and `z`.

## 2. Bundles (intent-based triage)

A fixed, system-level taxonomy (`kind=system`, translatable, admin-extendable) assigned to every message:

| Bundle | Main signals (rules first, AI only when unsure) |
|---|---|
| **Human** | sender is a known human correspondent, no `List-*`, no `Auto-Submitted`, reply history exists |
| **Newsletters** | `List-Unsubscribe`, `List-Id`, bulk `Precedence`, high HTML/text ratio, ESP headers |
| **Receipts and invoices** | amount + currency entities, `invoice/receipt/factuur/facture/Rechnung` lexicon, PDF attachment, transactional ESP |
| **Notifications** | `Auto-Submitted: auto-generated`, no-reply senders, SaaS domains (GitHub, Jira…) |
| **Outreach** | first contact, no prior thread, sales lexicon, tracking pixels, sequence patterns |
| **Security** | login alerts, 2FA codes, password resets, DMARC/DKIM failures, phishing indicators |
| **Calendar** | `text/calendar` parts |
| **Personal** | optional, off by default |

- **Pipeline:** a deterministic scorer (Go, under 1 ms per message, explainable features) yields a probability per bundle. If the top score is below 0.8, the message goes into the AI queue for a constrained classification. The result stores `source`, `confidence` and the main features that drove it ("List-Unsubscribe header, sender never replied to").
- **UI:** the inbox can show **Human first** with collapsed bundle rows ("Newsletters · 214 new" as one row that expands in place). This is a view preference, not a move.
- **Corrections** ("This is Human") train sender-level overrides at once (`rule: from:x → bundle:human`), with no model retraining.

## 3. Rules (deterministic auto-classification)

- A rule is `when <query> then <actions>`. Actions: add tag, set category, add to case, set bundle, mark VIP, notify (SSE badge). There are no mailbox actions (G-03).
- Rules run on new mail during sync and can be **backfilled** over history with a preview: "This rule would affect 1,284 messages: preview / apply / apply to new mail only".
- The rule editor is the query editor plus action chips, with live match counts.
- **AI-suggested rules:** after a user accepts many similar classifications (≥ 10 from the same sender/domain into the same category), the app suggests "Always put mail from @acme.be into Clients/Acme?"

## 4. Cases (manual virtual folders for investigations)

- A case is an ordered collection of messages and threads with per-item notes, a description, a status (open/closed) and an **export profile** (cover page, index, which headers, redaction, attachments inline or appended).
- Add to a case from anywhere: a selection, the reader, a search, an MCP tool call, or drag and drop. `c` opens the case picker.
- **Case timeline:** a chronological view of all items across threads, with gaps highlighted ("No messages 14–28 Mar").
- A case can be **frozen** as an immutable snapshot (hashes of the included raw messages). That supports chain-of-custody exports, see 09 §4.

## 5. Correspondents and organisations

- Each **person card** shows the display names seen, all addresses (merged aliases), first and last contact, a monthly volume sparkline in both directions, median reply time (yours and theirs), top categories, shared threads and attachments exchanged.
- An **organisation** groups people by domain, merged with AI-extracted org entities (signatures, e.g. "Acme NV"), and shows the same rollups.
- The **relationship graph** (ECharts `graph`) is the user plus correspondents, edges weighted by thread co-participation. Clicking a node filters the list. It is limited to the top 150 nodes with a "show more" control.
- **VIP** is a manual flag or a suggestion (high two-way volume, fast replies) that feeds `is:vip` and the VIP lens.

## 6. Follow-up radar (creative)

These are computed from thread structure alone, no AI needed:
- `is:awaiting-reply`: you sent the last message, there's no answer after N days (default 3), and it contains a question (heuristic `?`, or AI when available).
- `is:unanswered-by-me`: someone asked you directly (you're in To, a question was detected) and you never replied.
- Both ship as optional lenses with age buckets (3 d / 1 w / 1 m+). They are lenses only. The landing page is not a digest or "what changed" feed (P-6).

## 7. Attachment shelf (creative)

- A gallery and table of **all attachments** across the mailbox, deduplicated by SHA-256 ("this PDF was sent 7 times in 4 threads"), with facets (type, size, sender, year, category) and a preview (PDF first page, images).
- Jump from an attachment to every message that carried it. Each attachment can be downloaded on its own or as a zip of a selection.

## 8. Ignore: hiding things everywhere, reversibly

Some mail should never appear again in search, categories, analytics or AI: a topic you want out of your life, a vendor's spam with a real sender, a thread you've finished with. **Ignore** is that state. It is per user and separate from tags, categories and IMAP (never written to the server).

**Targets**
- **Message.** Ignore one message.
- **Thread (mute).** Ignore the thread, including replies that arrive later.
- **Rule (live query).** Ignore everything matching a query, such as `"Project Zebra" OR from:vendor-x.com`. The rule is stored in the query language, so it's visible and editable. It applies to mail that arrives later. Creating a rule shows the match count first, the same as rules in §3.
- **Exception (rehabilitate).** Explicitly restore a message, which overrides any rule for that message. Exceptions outlive the rule, so restoring one message from a rule doesn't unignore the rest.

**Effect: one choke point.** Every read path goes through the search planner (05 §2). The planner adds `NOT suppressed` to every query, unless the caller is the Ignored view or the rehabilitation code. The paths covered:
- search results, counts, facets, histogram/scrubber, suggestions;
- lenses, saved views and their counts;
- category and taxonomy results, and classification (ignored content is not classified);
- bundles, correspondents, the relationship graph;
- analytics: reports, drill-down, rollups (see 03 §7), snapshots;
- AI: briefings, synthesis, NL-query results, entity facets. Ignored content is not sent to AI at all;
- MCP results, and exports (excluded by default).

Nothing else may query contents directly. A lint rule forbids SQL on mail tables outside the planner and the ignore module.

**Visibility (IGN-4).** Normal views show no notice about hidden mail. The Ignored view is the only place that shows hidden items and counts. Known trade-off: a rule can hide something you later search for and don't find. The mitigation is that the Ignored view is one click away and searchable with the full query language. Revisit if that bites in practice.

**Finding and restoring.** `in:ignored` (or `is:ignored`) opens the **Ignored** view. Every ignored message shows why it's hidden: the rule that matched it, or "ignored manually". From there you can restore a message (creates an exception), restore a whole rule, or delete a rule. Ignored content stays searchable inside that view with the full query language.

**AI and storage.** Ignored content is excluded from new AI work. Existing derived data (embeddings, classifications, entities) is kept, so restoring an item doesn't mean reprocessing it. The raw source cache (G-13) evicts ignored items first. Derived data for ignored items is never returned by any path except the Ignored view.

**Audit.** Each ignore, restore, rule creation and rule deletion is recorded in the user's own activity log, with the query and the affected count.

**Rule preview (IGN-3).** Creating a rule never hides anything until the user has seen it. The app shows the match count, a sample of about 20 subjects and senders, and the mailboxes affected. The rule applies to history and to new mail only after confirmation. Editing a rule repeats the preview for the changed matches only.

**Deleting a rule (IGN-5).** The messages that rule hid come back, except those with a manual ignore or an exception. The Ignored view shows the count before and after, and the change is in the activity log.
