-- +goose Up
-- The text of messages and the two full-text vectors (04 §3, 05 §4). A message's text is read by the text pass of
-- the sync, after its metadata is in; until then only its subject and people are searchable.

alter table contents add column body_text text;                 -- plain text, at most 256 KB (mail.MaxText)
alter table contents add column snippet text;                   -- the start of the text, without quotations
alter table contents add column text_note text;                 -- why no text was read: 'too large', 'unreadable'
alter table contents add column tsv tsvector;                   -- english, weighted: subject A, people B, body C
alter table contents add column tsv_exact tsvector;             -- simple + unaccent: exact tokens such as invoice numbers
create index contents_tsv_idx on contents using gin (tsv);
create index contents_tsv_exact_idx on contents using gin (tsv_exact);

-- The vectors are computed here and nowhere else, so every way a row changes (the metadata, the text, a tombstone)
-- leaves them right. Only the columns they are made of cause a recomputation.
-- +goose StatementBegin
create function frk_contents_vectors() returns trigger language plpgsql as $$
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

-- Messages indexed before this migration get their vectors now: a no-op write fires the trigger on every row.
update contents set subject = subject;

-- +goose Down
drop trigger contents_vectors on contents;
drop function frk_contents_vectors();
drop index contents_tsv_exact_idx;
drop index contents_tsv_idx;
alter table contents drop column tsv_exact, drop column tsv, drop column text_note, drop column snippet, drop column body_text;
