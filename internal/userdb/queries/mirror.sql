-- name: UpsertMailbox :one
-- Discovery: a folder the server has. A folder that was gone and is back is no longer gone.
insert into mailboxes (name, delimiter, special_use, messages, unseen)
values ($1, $2, $3, $4, $5)
on conflict (name) do update
  set delimiter = excluded.delimiter, special_use = excluded.special_use, gone_at = null
returning *;

-- name: GetMailbox :one
select * from mailboxes where name = $1;

-- name: ListMailboxes :many
select * from mailboxes order by name;

-- name: MarkMailboxesGone :exec
-- Folders the server no longer lists. Their messages are kept until the next pass confirms they are gone.
update mailboxes set gone_at = coalesce(gone_at, now()) where gone_at is null and not (name = any($1::text[]));

-- name: BeginMailboxSync :exec
update mailboxes set sync_state = 'syncing', last_error = null where id = $1;

-- name: SetMailboxProgress :exec
update mailboxes set pending = $2 where id = $1;

-- name: ResetMailbox :exec
-- The server's UIDVALIDITY changed: every UID this index knew is meaningless now.
delete from message_locations where mailbox_id = $1;

-- name: FinishMailboxSync :exec
update mailboxes set sync_state = 'ready', last_error = null, pending = 0, last_synced_at = now(),
  uidvalidity = $2, uidnext = $3, highest_modseq = $4,
  messages = (select count(*) from message_locations ml where ml.mailbox_id = mailboxes.id and ml.expunged_at is null),
  unseen = (select count(*) from message_locations ml where ml.mailbox_id = mailboxes.id and ml.expunged_at is null and not ('\Seen' = any(ml.flags)))
where mailboxes.id = $1;

-- name: FailMailboxSync :exec
update mailboxes set sync_state = 'error', last_error = $2 where id = $1;

-- name: LiveUIDs :many
-- The UIDs the index holds for this copy of the mailbox.
select uid from message_locations where mailbox_id = $1 and uidvalidity = $2 and expunged_at is null order by uid;

-- name: ExpungeLocations :many
-- These UIDs are no longer on the server. Returns the messages they were copies of.
update message_locations set expunged_at = now()
where mailbox_id = $1 and uidvalidity = $2 and uid = any($3::bigint[]) and expunged_at is null
returning content_id;

-- name: TombstoneOrphans :execrows
-- Messages with no copy left on the server keep their metadata and lose their text (03 §3, G-17).
update contents set state = 'removed', removed_at = now(), body_text = null, snippet = null, text_note = null
where id = any($1::bigint[]) and state <> 'removed'
  and not exists (select 1 from message_locations l where l.content_id = contents.id and l.expunged_at is null);

-- name: CountContents :one
select count(*) from contents;

-- name: ListMailboxStatus :many
-- Every folder with how much of it the index holds, and how many of its messages still wait for their text.
select m.name, m.special_use, m.sync_state, m.pending, m.messages as on_server, m.last_synced_at, m.excluded, m.gone_at,
  (select count(*) from message_locations l where l.mailbox_id = m.id and l.expunged_at is null) as indexed,
  (select count(distinct l.content_id) from message_locations l join contents c on c.id = l.content_id
    where l.mailbox_id = m.id and l.expunged_at is null
      and (c.state = 'metadata' or (c.state = 'text' and c.has_attachments and not c.attachments_read))) as text_pending,
  (m.last_error is not null)::boolean as failing
from mailboxes m where m.gone_at is null order by m.name;
