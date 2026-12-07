# The sync: how the search index follows Dovecot

The index is a copy of the *metadata* of the user's mailbox in their own database (docs/ops/databases.md): who wrote
what, when, in which folder, with which flags. Reading the text of messages and searching it come next (docs/spec/04
§3, docs/spec/05). The sync only ever reads from Dovecot (EXAMINE, SEARCH, FETCH with BODY.PEEK), and the same
source-level guard that protects the interactive reader covers it.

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

Messages are identified by their Message-ID (or, for the rare message without one, by a hash of its date, sender,
subject and size), not by folder and UID. A message that is moved or copied between folders is the same message.

## Watching it

`GET /api/v1/sync` shows, per folder, `state` (new, syncing, ready, error), how many messages are `indexed`, how many
the server held (`on_server`), how many are still `pending`, and whether the last pass failed. It reads only the index
and never contacts Dovecot. `POST /api/v1/sync` asks for a refresh now. Error details stay in the server's log.

A folder is `error` after a failed pass and is tried again by the next poll (and by the job's own retries, five at most).
A wrong password is never retried: the job is cancelled, the password is marked failing like everywhere else, and
nothing contacts Dovecot for that user until they enter it again.

## Measured

On the seeded dev Dovecot, on a laptop: alice's 10,000 messages in 7 folders are indexed in 1.7 s (about 5,800
messages/s, against the plan's bar of 300), and a pass with nothing new over all seven folders takes 62 ms.

## Not built yet

The watcher (IDLE/NOTIFY, so new mail appears within seconds instead of at the next poll), the text pass, threading, and
folder exclusion settings. Moves are not recognised as moves, but need no special handling: they are a new copy and a
gone copy of the same message.
