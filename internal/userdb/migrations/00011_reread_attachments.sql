-- +goose Up
-- Every message that has attachments is read once more. The first reading skipped any attachment that had a Content-ID, which
-- Outlook gives to the PDFs and documents it attaches, so those were never read, OCR'd or listed (docs/spec/31, ATT-6). The text
-- pass reads them again (it does so for messages whose attachments are not yet read), then marks them read.
update contents set attachments_read = false where state = 'text' and has_attachments;

-- +goose Down
-- Nothing to undo: a message read again is read again.
select 1;
