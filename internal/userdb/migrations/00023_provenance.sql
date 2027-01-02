-- +goose Up
-- Who put a tag on a message or a message in a case, and why, when it was not the person by hand: the name of the access token, and
-- the reason it gave (docs/spec/15 FB-A2). A bulk batch keeps the same, so a whole run of an agent can be seen and undone as one.
alter table bulk_batches add column actor text, add column rationale text;
alter table content_tags add column actor text, add column rationale text;
alter table case_items add column actor text, add column rationale text;

-- +goose Down
alter table case_items drop column rationale, drop column actor;
alter table content_tags drop column rationale, drop column actor;
alter table bulk_batches drop column rationale, drop column actor;
