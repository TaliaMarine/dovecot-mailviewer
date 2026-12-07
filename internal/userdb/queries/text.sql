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

-- name: SearchMessages :many
-- Keyword search over the live messages: a message is found by its subject and people as soon as its metadata is in,
-- and by its text once the text pass has read it. Matches in either vector count; the exact vector is the one that
-- finds invoice numbers and other tokens the stemmer would change.
with q as (
  select websearch_to_tsquery('english', sqlc.arg(query)) as en,
         websearch_to_tsquery('simple', unaccent(sqlc.arg(query))) as ex
)
select c.id, c.subject, c.from_name, c.from_addr, c.sent_at, c.received_at, c.snippet, c.has_attachments, c.state,
  loc.mailbox, loc.uid, loc.uidvalidity,
  greatest(ts_rank_cd(c.tsv, q.en), ts_rank_cd(c.tsv_exact, q.ex))::real as rank
from contents c
cross join q
join lateral (
  select m.name as mailbox, l.uid, l.uidvalidity
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by m.name = 'INBOX' desc, l.internal_date desc
  limit 1
) loc on true
where (c.tsv @@ q.en or c.tsv_exact @@ q.ex)
order by rank desc, c.received_at desc, c.id desc
limit sqlc.arg(max_rows);
