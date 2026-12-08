-- +goose Up
-- Attachments (docs/spec/04 §3, 03 §3, G-18): what each message carries, and the text that could be read from it, so that
-- a word in an invoice PDF finds the message it came with. Each attachment keeps a note when no text was read, saying why.

create table attachments (
  content_id bigint not null references contents,
  idx        int not null,                  -- the attachment's number in the message, as the reader gives it
  filename   text not null,
  mime       text not null,
  size_bytes bigint not null default 0,
  text_note  text,                          -- why no text was read: 'too large', 'unreadable', 'no text reader for this type' …
  primary key (content_id, idx)
);

-- The text of all of a message's attachments, and their names: at most 256 KB. It is searched with the message.
alter table contents add column attachment_text text;
-- Whether the message's attachments have been read. Messages with none have nothing to read; the others are read by the
-- text pass, once, including those indexed before attachments were read at all.
alter table contents add column attachments_read boolean not null default false;
update contents set attachments_read = true where not has_attachments;

-- The vectors now take the attachments' text and names at the lowest weight (D, 05 §4).
-- +goose StatementBegin
create or replace function frk_contents_vectors() returns trigger language plpgsql as $$
declare
  people text;
begin
  people := coalesce(new.from_name, '') || ' ' || coalesce(new.from_addr, '') || ' ' ||
    coalesce((select string_agg(coalesce(a->>'name', '') || ' ' || coalesce(a->>'addr', ''), ' ')
              from jsonb_array_elements(new.to_addrs || new.cc_addrs) as a), '');
  new.tsv := setweight(to_tsvector('english', coalesce(new.subject, '')), 'A')
          || setweight(to_tsvector('english', people), 'B')
          || setweight(to_tsvector('english', coalesce(new.body_text, '')), 'C')
          || setweight(to_tsvector('english', coalesce(new.attachment_text, '')), 'D');
  new.tsv_exact := to_tsvector('simple', unaccent(coalesce(new.subject, '') || ' ' || people || ' ' || coalesce(new.body_text, '') ||
    ' ' || coalesce(new.attachment_text, '')));
  return new;
end $$;
-- +goose StatementEnd
drop trigger contents_vectors on contents;
create trigger contents_vectors before insert or update of subject, from_name, from_addr, to_addrs, cc_addrs, body_text, attachment_text
  on contents for each row execute function frk_contents_vectors();

-- +goose Down
drop trigger contents_vectors on contents;
-- +goose StatementBegin
create or replace function frk_contents_vectors() returns trigger language plpgsql as $$
declare
  people text;
begin
  people := coalesce(new.from_name, '') || ' ' || coalesce(new.from_addr, '') || ' ' ||
    coalesce((select string_agg(coalesce(a->>'name', '') || ' ' || coalesce(a->>'addr', ''), ' ')
              from jsonb_array_elements(new.to_addrs || new.cc_addrs) as a), '');
  new.tsv := setweight(to_tsvector('english', coalesce(new.subject, '')), 'A')
          || setweight(to_tsvector('english', people), 'B')
          || setweight(to_tsvector('english', coalesce(new.body_text, '')), 'C');
  new.tsv_exact := to_tsvector('simple', unaccent(coalesce(new.subject, '') || ' ' || people || ' ' || coalesce(new.body_text, '')));
  return new;
end $$;
-- +goose StatementEnd
create trigger contents_vectors before insert or update of subject, from_name, from_addr, to_addrs, cc_addrs, body_text
  on contents for each row execute function frk_contents_vectors();
alter table contents drop column attachments_read, drop column attachment_text;
drop table attachments;
