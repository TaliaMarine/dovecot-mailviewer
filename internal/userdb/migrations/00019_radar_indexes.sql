-- +goose Up
-- The follow-up radar, the correspondents and the shelf (docs/spec/06 §5-7) read the same two things about every message: who sent it, and whether it
-- asks something. Measured on 100,000 messages (docs/spec/31, RADAR-3), asking the text of every body for every query cost more than the
-- bars allow, so the question is decided once, when the body is written.

-- A message asks something when an unquoted line has a question mark that ends a sentence (not one in a web address). The text pass writes
-- body_text, and this follows it: there is nothing to keep in step. It is the same test the planner used to run on every row.
alter table contents add column has_question boolean generated always as
  (coalesce(body_text, snippet, '') ~ E'(^|\\n)[^>\\n][^\\n]*\\?(\\s|$)') stored;

-- Mail from a person, in any case of letters: correspondents, is:vip, and the radar's "sent by me".
create index contents_from_lower_idx on contents (lower(from_addr));
-- The radar looks only at messages that ask something, from the person (is:awaiting-reply) or to them (is:unanswered-by-me).
create index contents_question_from_idx on contents (lower(from_addr), received_at) where has_question;
create index contents_question_recv_idx on contents (received_at) where has_question;

-- The attachment shelf looks only at messages that carry attachments, about one in ten.
create index contents_attachments_idx on contents (id) where has_attachments;

-- +goose Down
drop index contents_attachments_idx;
drop index contents_question_recv_idx;
drop index contents_question_from_idx;
drop index contents_from_lower_idx;
alter table contents drop column has_question;
