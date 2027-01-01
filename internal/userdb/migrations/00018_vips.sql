-- +goose Up
-- VIPs (docs/spec/06 §5): the addresses the person marked as important. It is the person's own data and is never written to IMAP.
-- An address is stored in lower case, as the correspondents are merged by address. `is:vip` matches mail from these addresses.
create table vips (
  address    text primary key check (address = lower(address) and length(address) between 3 and 254),
  created_at timestamptz not null default now()
);

-- +goose Down
drop table vips;
