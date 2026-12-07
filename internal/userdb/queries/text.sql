-- name: TextCandidates :many
-- The messages of one folder whose text has not been read yet, newest first. A message with two copies in the folder
-- is listed once, under the lower UID.
select uid, content_id, size_bytes from (
  select distinct on (c.id) l.uid, c.id as content_id, c.size_bytes, c.received_at
  from message_locations l join contents c on c.id = l.content_id
  where l.mailbox_id = $1 and l.uidvalidity = $2 and l.expunged_at is null and c.state = 'metadata'
  order by c.id, l.uid
) t
order by received_at desc, uid desc;

-- name: MarkTextSkipped :exec
-- A message the text pass will not download (too large): it counts as read, with no text, and says why.
update contents set state = 'text', text_note = $2 where id = any($1::bigint[]) and state = 'metadata';
