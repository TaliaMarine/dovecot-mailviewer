# The sync: how the search index follows Dovecot

The index is a copy of the user's mailbox in their own database (docs/ops/databases.md): who wrote what, when, in which
folder, with which flags, and the text of each message, which is what search looks through. The sync only ever reads
from Dovecot (EXAMINE, SEARCH, FETCH with BODY.PEEK), and the same source-level guard that protects the interactive
reader covers it.

## What runs

| Job | Does | Queue |
|---|---|---|
| `sync_poll` | every 2 minutes, queues `sync_user` for everyone whose mailbox is connected and whose password is not known to be wrong | `sync` |
| `sync_user` | lists the user's folders on the server, records them, queues `sync_mailbox` for each (INBOX first, then Sent, then the rest, Junk and Trash last) | `sync` |
| `sync_mailbox` | one pass over one folder | `sync` |

Connecting a mailbox queues `sync_user` at once, so the first index starts without waiting for the poll. The `sync` queue
runs at most four jobs at a time, and each user's background reads use a connection of their own, so a long first sync
never holds up the connection that answers the user's clicks. Jobs are unique per user and folder while one waits or
runs, so a refresh while a pass is under way adds nothing.

## What a pass does

There are no checkpoints to keep. The difference between the server and the index is the progress:

1. EXAMINE the folder (with CONDSTORE when the server has it) and ask for all its UIDs (`UID SEARCH ALL`, a few
   kilobytes even for 100,000 messages with ESEARCH).
2. UIDs the server has and the index lacks are fetched **newest first**, 200 at a time, each batch in one
   transaction. The newest mail is searchable first, and a pass that is stopped loses nothing.
3. UIDs the index holds that the server no longer lists were expunged. Their copies are marked, and a message left with
   no copy at all becomes a *tombstone*: it keeps its metadata (so a note or a case can still say what it was) and is
   marked removed.
4. Flags that changed since the last pass are updated: `FETCH ... (CHANGEDSINCE n)` with CONDSTORE, a full comparison
   without. Flags other clients set (`\Seen`, `\Flagged`, keywords) are kept as they are; the app never writes them.
5. If the folder's UIDVALIDITY changed, every UID the index knew is meaningless: they are dropped and the folder is
   fetched again. Messages are matched by their Message-ID, so nothing a user attached to them is lost, and the ones
   the server no longer holds become tombstones.
6. **The text pass** (`internal/syncer/text.go`) then reads the body of each message of the folder whose text is not
   read yet, newest first. It downloads the whole source with `BODY.PEEK[]`, in batches held under 8 MB, and stores
   the plain text (at most 256 KB), a snippet, and the SHA-256 of the source. A message over 10 MB is not downloaded:
   it keeps its place with the note "too large". A message that cannot be parsed gets "unreadable". Neither is tried
   again. The text of a message that two folders hold is read once.

A message is searchable by its subject and its people as soon as step 2 has stored it, and by its words once step 6
has read it. The two full-text vectors (`tsv`, the english one with subject, people and body weighted, and `tsv_exact`,
the simple one with accents removed, for invoice numbers and other exact tokens) are kept by a trigger on `contents`,
so every change to a row leaves them right.

Messages are identified by their Message-ID (or, for the rare message without one, by a hash of its date, sender,
subject and size), not by folder and UID. A message that is moved or copied between folders is the same message.

## Searching

`GET /api/v1/search?q=…&limit=…` searches the index in the query language of docs/spec/05 §1 (decisions QL-1 to QL-6):

- words and `"phrases"`, with `OR` (capitals) binding tighter than the implicit AND, and `-` to leave a term out;
  `word*` matches the start of a word;
- `from:`, `to:`, `cc:`, `participant:`, `subject:`, `body:`, `list:` (substring matches; `from:@acme.test` is a domain);
- `in:INBOX`, `in:"Projects/Q4"` or a kind of folder such as `in:sent` and `in:archive`, and `in:any`;
- `is:flagged`, `is:answered` (the server's flags), `is:read` and `is:unread` (the app's own read state), `has:attachment`;
- `after:2025-03-01`, `before:2025-06-30`, `date:2025`, `date:2025-03`, `newer:30d`, `older:2y`;
- `size:>5MB`, `size:<800KB`, `size:>=2048` (units are powers of 1024).
- `has:pdf`, `has:image`, `has:docx`, `has:xlsx`, and `filename:*.pdf` (`*` and `?` are wildcards): from the attachment records.
- `lens:"Name"`: another lens, written into the query (see Lenses). A lens that refers back to itself is refused.

Results are the best match first, then the newest, each with the folder and UID to open the message from. Only messages
with a copy on the server are returned, and messages that live only in folders the user has left out of the index never
are. Fields the index cannot answer yet (`tag:`, `thread:`, `is:vip`, and the rest) are refused with the
character they start at, rather than matching nothing. An error reads, for example, `the tag: search is not available
yet (character 8)`.

The facet rail and the timeline are `GET /api/v1/search/facets` and `GET /api/v1/search/histogram`. The facets count
folders, attachments and the total, each without the query's own filter for that facet (decisions FAC-1, FAC-2). The
timeline counts matching messages per month, without the query's date terms (TL-1).

Measured on alice's 10,000 messages, after `ANALYZE`: 2 to 25 ms per query. Not measured yet: the 100,000 messages that
the plan's bar is set for, where the substring matches on subject, body and people will grow with the table.

## The watch

Each connected user has one connection of its own that waits on one folder, INBOX by default (IDLE, decisions WATCH-1 to WATCH-4). `FRK_WATCH_FOLDER` changes the folder, and `none` turns the watch off, which suits an archive that receives no new mail. When the
server reports a change (new mail, an expunge, a flag change), the watch waits half a second for the burst to settle,
then queues one pass over INBOX on the sync queue. A reconnect is followed by one pass, so changes made while the
connection was down are caught up. The watch runs on worker instances, and is started and stopped as users connect and
disconnect. A user whose password is failing is not contacted: the watch checks their state every five minutes.

On the dev stack, a message appended while the watch waits is in the index in about 650 ms (`TestWatchSeesNewMailWithinSeconds`).

## Watching it

`GET /api/v1/sync` shows, per folder, `state` (new, syncing, ready, error), how many messages are `indexed`, how many
the server held (`on_server`), how many are still `pending` (metadata), how many still await their `text_pending`, and
whether the last pass failed. `indexing` is true while any of those is not done, so the search notice is not shown as
finished while words are still missing. It reads only the index
and never contacts Dovecot. `POST /api/v1/sync` asks for a refresh now. Error details stay in the server's log.

A folder is `error` after a failed pass and is tried again by the next poll (and by the job's own retries, five at most).
A wrong password is never retried: the job is cancelled, the password is marked failing like everywhere else, and
nothing contacts Dovecot for that user until they enter it again.

## Measured

On the seeded dev Dovecot, on a laptop:

- alice's 10,000 messages in 7 folders, metadata only: 1.7 s (about 5,800 messages/s).
- the same, with the text of every message read as well: 3.8 to 4.2 s (about 2,400 to 2,650 messages/s, against the
  plan's bar of 300 for the metadata pass). The text pass roughly doubles the first sync.
- a pass with nothing new over all seven folders: about 60 to 100 ms, with no body downloaded.

The test `TestAlicesTextIsReadAndSearchable` checks, against the real server, that every message's text is read, that
the server's unseen counts do not move, that a hostile message's visible words are found, and that a word from a stored
body finds its message.

## Not built yet

- The text pass's bandwidth limit (bounded bytes per second) and its own priority: it runs inside the folder's pass
  now, and it downloads whole messages rather than only the text parts.
- Language detection, and quotation and signature removal beyond the simple rule for
  quoted lines.
- Deduplication of identical messages by hash.
- Folder exclusion settings in the app: the `excluded` flag exists and is honoured, but nothing sets it yet.
- The query language, facets, the lens, and the search quality gate (docs/spec/05 §8), which needs the user's own
  questions.

Moves are not recognised as moves, but need no special handling: they are a new copy and a gone copy of the same
message.

## Attachments

The text pass also reads each message's attachments (decisions ATT-1 to ATT-5). DOCX, XLSX and text files are read in
Go; PDFs are read by `pdftotext`, which is looked for on the PATH, or at `FRK_PDFTOTEXT`. Without it PDFs are indexed by
name only, and each says so in its note. A worker's environment must have poppler installed for PDF text; the container
image of P10 will. The names and the text of the attachments are searched with the message, and an unreadable attachment
only loses its own text.

### OCR

Pictures and PDFs that are scans are read by a job on its own queue (`ocr`, one worker), with `tesseract`; PDF pages are
turned into pictures by `pdftoppm` (poppler). Both are looked for on the PATH, or at `FRK_TESSERACT` and `FRK_PDFTOPPM`.
`FRK_OCR=off` turns it off; with no `tesseract` it is off by itself, and the attachments say "waiting for OCR". English is read
unless `FRK_OCR_LANG` names more (`eng+nld+fra`; their tesseract data files must be installed), and only the first 5 pages
of a PDF. The job fetches each message again from the server, since
attachments are not kept (decisions OCR-1 to OCR-4).

## Reading the results

- Each hit carries `subject_parts` and `snippet_parts`: the text cut at the words searched for, which the list marks.
  A match in the people, in a prefix term or beyond the first 60,000 characters of the text leaves the stored snippet.
- `GET /search?group=thread` and `group=sender` return one row for each conversation or sender, with `group_count`.
- `GET /search/parse?q=…` cuts a query into clauses (words, phrases, field terms, ORs, groups) with where each is and the
  query without it or negated. A query that cannot be read is refused with its place, as the search is.

## Measuring search quality

`task eval:search -- -user you@example.com` runs the questions in `testdata/eval/search/questions.yaml` (see the README
there) and says whether the gate of docs/spec/05 §8 is passed; `task eval:list -- -user … -query "…"` lists a search's
results with their stable keys. Both read the database named by the usual settings, so run them where the app runs.
