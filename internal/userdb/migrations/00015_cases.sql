-- +goose Up
-- Cases (docs/spec/06 §4): a collection of messages gathered for one matter, with a note on each and a status. Like tags, a case is
-- the person's own and is never written to IMAP. Items refer to a message by its id in the index and by its stable key, so that the
-- case can be linked again after the index is rebuilt, and a message that has been removed from the server stays in the case as a
-- tombstone (G-17).
create table cases (
  id          bigint generated always as identity primary key,
  name        text not null check (length(btrim(name)) between 1 and 80),
  description text not null default '' check (length(description) <= 5000),
  status      text not null default 'open' check (status in ('open', 'closed')),
  created_at  timestamptz not null default now(),
  updated_at  timestamptz not null default now()
);
create unique index cases_name_key on cases (lower(name));

create table case_items (
  case_id    bigint not null references cases on delete cascade,
  content_id bigint not null references contents on delete cascade,
  stable_key text not null,
  note       text not null default '' check (length(note) <= 5000),
  source     text not null default 'user' check (source in ('user', 'rule', 'ai', 'mcp')),
  added_at   timestamptz not null default now(),
  primary key (case_id, content_id)
);
create index case_items_content_idx on case_items (content_id);

-- A bulk batch is now about a tag or about a case, and says who asked for it (a person, or a rule's backfill).
alter table bulk_batches alter column tag_id drop not null;
alter table bulk_batches add column case_id bigint references cases on delete cascade;
alter table bulk_batches add column source text not null default 'user' check (source in ('user', 'rule', 'ai', 'mcp'));
alter table bulk_batches drop constraint bulk_batches_kind_check;
alter table bulk_batches add constraint bulk_batches_kind_check check (kind in ('tag.add', 'tag.remove', 'case.add', 'case.remove'));
alter table bulk_batches add constraint bulk_batches_target_check check ((tag_id is not null) <> (case_id is not null));
-- What taking a message out of a case removed, so that undo puts back the note too.
alter table bulk_changes add column prev_note text;
alter table bulk_changes add column prev_added_at timestamptz;

-- +goose Down
delete from bulk_batches where case_id is not null;
alter table bulk_changes drop column prev_added_at;
alter table bulk_changes drop column prev_note;
alter table bulk_batches drop constraint bulk_batches_target_check;
alter table bulk_batches drop constraint bulk_batches_kind_check;
alter table bulk_batches add constraint bulk_batches_kind_check check (kind in ('tag.add', 'tag.remove'));
alter table bulk_batches drop column source;
alter table bulk_batches drop column case_id;
alter table bulk_batches alter column tag_id set not null;
drop table case_items;
drop table cases;
