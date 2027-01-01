-- +goose Up
-- The export formats of the second half of P3 (docs/spec/09): XLSX, a zip of Maildir folders, a zip of the attachments, and PDF.
-- "options" holds what a format lets the person choose (for the attachments zip, the layout: flat or by-message).
alter table exports drop constraint exports_format_check;
alter table exports add constraint exports_format_check
  check (format in ('eml-zip', 'mbox', 'csv', 'json', 'xlsx', 'maildir-zip', 'attachments-zip', 'pdf'));
alter table exports add column options jsonb not null default '{}';

-- +goose Down
-- Exports in a format the older code cannot write are removed with their rows (their files are swept as expired ones are).
delete from exports where format not in ('eml-zip', 'mbox', 'csv', 'json');
alter table exports drop column options;
alter table exports drop constraint exports_format_check;
alter table exports add constraint exports_format_check check (format in ('eml-zip', 'mbox', 'csv', 'json'));
