-- +goose Up
-- The text of each attachment on its own (docs/spec/15 §8, G-18): what pdftotext, the Office readers and OCR made of it, kept per
-- attachment so that it can be read back (by the file browser and by an AI agent through MCP: the web pod has no PDF reader of its
-- own), and searched on its own with attachment:word, apart from the message's subject, people and body.
--
-- contents.attachment_text still holds the names and the text of all of a message's attachments together, for the ordinary search.

create table attachment_texts (
  content_id bigint not null,
  idx        int not null,
  source     text not null default 'extract' check (source in ('extract', 'ocr')),
  body       text not null,
  tsv        tsvector,        -- english
  tsv_nl     tsvector,        -- dutch
  tsv_fr     tsvector,        -- french
  tsv_exact  tsvector,        -- simple, accents folded
  primary key (content_id, idx),
  foreign key (content_id, idx) references attachments (content_id, idx) on delete cascade
);
create index attachment_texts_tsv_idx on attachment_texts using gin (tsv);
create index attachment_texts_tsv_nl_idx on attachment_texts using gin (tsv_nl);
create index attachment_texts_tsv_fr_idx on attachment_texts using gin (tsv_fr);
create index attachment_texts_tsv_exact_idx on attachment_texts using gin (tsv_exact);

-- +goose StatementBegin
create function frk_attachment_vectors() returns trigger language plpgsql as $$
declare
  t text := frk_fold(new.body);
begin
  new.tsv := to_tsvector('english', t);
  new.tsv_nl := to_tsvector('dutch', t);
  new.tsv_fr := to_tsvector('french', t);
  new.tsv_exact := to_tsvector('simple', unaccent(t));
  return new;
end $$;
-- +goose StatementEnd
create trigger attachment_texts_vectors before insert or update of body on attachment_texts
  for each row execute function frk_attachment_vectors();

-- Every message with attachments is read once more, so that the text of each attachment is kept on its own. What OCR made of a
-- scan is not lost by this: a scan whose text was read by OCR before this table existed is read by OCR again (its text is not in
-- the table yet), and every decision OCR made with a note (too small, nothing found) is kept.
update contents set attachments_read = false where state = 'text' and has_attachments;

-- +goose Down
drop trigger attachment_texts_vectors on attachment_texts;
drop function frk_attachment_vectors();
drop table attachment_texts;
