-- +goose Up
-- OCR (docs/spec/04 §3, G-18): pictures, and PDFs with no text of their own, are read by a job of their own. An
-- attachment waits for it with the note 'waiting for OCR'; this finds those without reading the whole table.
create index attachments_ocr_idx on attachments (content_id) where text_note = 'waiting for OCR';

-- Messages whose pictures were set aside as "no text reader" before there was OCR, and PDFs found to hold no text, are
-- read once more by the text pass, which now records them as waiting.
update contents set attachments_read = false
where state = 'text' and id in (
  select content_id from attachments
  where (text_note = 'no text reader for this type' and mime in ('image/png', 'image/jpeg', 'image/jpg', 'image/tiff', 'image/gif', 'image/bmp'))
     or (text_note = 'no text in it' and mime = 'application/pdf'));

-- +goose Down
drop index attachments_ocr_idx;
