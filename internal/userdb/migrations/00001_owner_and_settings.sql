-- +goose Up
-- The schema of one user's own database (ISO-1). The same migrations are applied to every user's database, as that
-- user's own role, so everything here is owned by the user and by nobody else.

-- Who this database belongs to. One row, written when the database is made. Every connection checks it against the
-- user it was opened for, so a mix-up of credentials or database names ends in an error instead of in somebody
-- reading another person's mail. (The spec's per-row user_id columns would be written by the same code that picks
-- the database, so they could not catch that.)
create table owner (
  user_id    bigint primary key,
  created_at timestamptz not null default now(),
  check (user_id > 0)
);
-- A second row can never be added, and the row can never change or go.
-- +goose StatementBegin
create function frk_owner_is_fixed() returns trigger language plpgsql as $$
begin
  raise exception 'the owner of this database cannot be changed';
end $$;
-- +goose StatementEnd
create trigger owner_update before update or delete on owner for each row execute function frk_owner_is_fixed();
create unique index owner_one_row on owner ((true));

-- Senders whose remote images the user chose to load automatically (12 §5). User-owned data.
create table image_senders (
  address    text primary key check (address = lower(address) and length(address) between 3 and 254),
  created_at timestamptz not null default now()
);

-- +goose Down
drop table image_senders;
drop table owner;
drop function frk_owner_is_fixed();
