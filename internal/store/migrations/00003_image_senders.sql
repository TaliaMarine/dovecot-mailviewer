-- +goose Up
-- Senders whose remote images the user chose to load automatically (12 section 5). Remote images are blocked unless the
-- user allows them for one message or for a sender. This is user-owned data; it moves to the user's own database
-- with the rest of it (ISO-1) when those exist.
create table image_senders (
  user_id    bigint not null references users on delete cascade,
  address    text not null check (address = lower(address) and length(address) between 3 and 254),
  created_at timestamptz not null default now(),
  primary key (user_id, address)
);

-- +goose Down
drop table image_senders;
