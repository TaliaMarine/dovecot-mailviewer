-- +goose Up
-- Extensions required by the data model (01 §3). pgvector is used from P5 on,
-- but creating it now catches a wrong database image early.
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS ltree;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- Helper for RLS policies: the user id of the current transaction, or NULL.
-- Set by store.WithUser through set_config('frk.user_id', ..., true).
CREATE FUNCTION frk_current_user() RETURNS text
LANGUAGE sql STABLE AS $$ SELECT nullif(current_setting('frk.user_id', true), '') $$;

-- +goose Down
DROP FUNCTION frk_current_user();
