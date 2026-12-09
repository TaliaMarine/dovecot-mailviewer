-- +goose Up
-- Dutch and French stemming beside the English one, and words that a slash used to glue together (docs/spec/31, LANG-1).
--
-- The English stemmer does not know that "plaatsen" is "plaats" or that "signé" and "signer" are one word, and the archive of the
-- person is mostly Dutch with French and English: every message is now indexed three times over, once per stemmer, and a word
-- matches in any of them. The exact vector (simple, no stemming, accents folded) stays for invoice numbers and the like.
--
-- The text search parser reads "a/b" as one token (a file path), so "Vreemde/Verveelende" could be found by neither word.
-- frk_fold turns a slash or backslash between two letters or digits into a space before any vector is made (and the same is
-- done to what is searched for). A slash anywhere else stays: "</tag>" and "http://" are read as they always were.

alter table contents add column tsv_nl tsvector;   -- dutch, weighted like tsv
alter table contents add column tsv_fr tsvector;   -- french, weighted like tsv
create index contents_tsv_nl_idx on contents using gin (tsv_nl);
create index contents_tsv_fr_idx on contents using gin (tsv_fr);

create function frk_fold(t text) returns text language sql immutable parallel safe as $$
  select regexp_replace(coalesce(t, ''), E'(?<=[[:alnum:]])[/\\\\](?=[[:alnum:]])', ' ', 'g')
$$;

-- +goose StatementBegin
create or replace function frk_contents_vectors() returns trigger language plpgsql as $$
declare
  people text;
  subj text := frk_fold(new.subject);
  body text := frk_fold(new.body_text);
  att text := frk_fold(new.attachment_text);
begin
  people := coalesce(new.from_name, '') || ' ' || coalesce(new.from_addr, '') || ' ' ||
    coalesce((select string_agg(coalesce(a->>'name', '') || ' ' || coalesce(a->>'addr', ''), ' ')
              from jsonb_array_elements(new.to_addrs || new.cc_addrs) as a), '');
  new.tsv := setweight(to_tsvector('english', subj), 'A') || setweight(to_tsvector('english', people), 'B')
          || setweight(to_tsvector('english', body), 'C') || setweight(to_tsvector('english', att), 'D');
  new.tsv_nl := setweight(to_tsvector('dutch', subj), 'A') || setweight(to_tsvector('dutch', people), 'B')
          || setweight(to_tsvector('dutch', body), 'C') || setweight(to_tsvector('dutch', att), 'D');
  new.tsv_fr := setweight(to_tsvector('french', subj), 'A') || setweight(to_tsvector('french', people), 'B')
          || setweight(to_tsvector('french', body), 'C') || setweight(to_tsvector('french', att), 'D');
  new.tsv_exact := to_tsvector('simple', unaccent(subj || ' ' || people || ' ' || body || ' ' || att));
  return new;
end $$;
-- +goose StatementEnd

-- Every message is indexed again, under the new rules: the trigger runs on any update that names one of its columns.
update contents set subject = subject;

-- +goose Down
drop index contents_tsv_fr_idx;
drop index contents_tsv_nl_idx;
alter table contents drop column tsv_fr, drop column tsv_nl;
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
drop function frk_fold(text);
