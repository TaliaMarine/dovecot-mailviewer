-- +goose Up
-- Trusted senders are the user's own data, so they live in the user's own database now (ISO-1). Nothing was
-- deployed with the table in the control database, so its rows are not carried over.
drop table image_senders;

-- +goose Down
create table image_senders (
  user_id    bigint not null references users on delete cascade,
  address    text not null check (address = lower(address) and length(address) between 3 and 254),
  created_at timestamptz not null default now(),
  primary key (user_id, address)
);
