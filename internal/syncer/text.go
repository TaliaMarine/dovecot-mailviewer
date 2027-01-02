package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

// The text pass reads the body of every message of a folder whose metadata is in but whose text is not (04 §3, the
// second pass). It runs after the metadata of the folder, newest message first, and it downloads only what it will
// keep: a message too large to be worth downloading is listed with no text and says why.

// MaxTextRaw is the largest message the text pass downloads. A bigger one is still searchable by its subject and
// people; its body is not read.
const MaxTextRaw = 10 << 20

// textBudget bounds the raw source held in memory at once, so a batch of big messages cannot use much memory.
const textBudget = 8 << 20

// textPass reads the text of the messages of one folder that have none yet. It returns how many it read.
func (s *Syncer) textPass(ctx context.Context, pool *pgxpool.Pool, q *udb.Queries, mb udb.Mailbox, validity int64, src Source) (int, error) {
	mailboxID := mb.ID
	rows, err := q.TextCandidates(ctx, udb.TextCandidatesParams{MailboxID: mailboxID, Uidvalidity: validity})
	if err != nil {
		return 0, err
	}
	read := 0
	var tooLarge []int64
	var batch []udb.TextCandidatesRow
	var bytes int64
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := s.readTexts(ctx, pool, src, batch)
		if err != nil {
			return err
		}
		read += n
		s.progress("reading text", mb.Name, read, len(rows))
		if s.cfg.afterText != nil {
			s.cfg.afterText(read)
		}
		batch, bytes = batch[:0], 0
		return nil
	}
	for _, r := range rows {
		if r.SizeBytes > MaxTextRaw {
			tooLarge = append(tooLarge, r.ContentID)
			continue
		}
		if len(batch) >= s.cfg.BatchSize || bytes+r.SizeBytes > textBudget {
			if err := flush(); err != nil {
				return read, err
			}
		}
		batch = append(batch, r)
		bytes += r.SizeBytes
	}
	if err := flush(); err != nil {
		return read, err
	}
	if len(tooLarge) > 0 {
		note := "too large"
		if err := q.MarkTextSkipped(ctx, udb.MarkTextSkippedParams{Column1: tooLarge, TextNote: &note}); err != nil {
			return read, err
		}
	}
	return read, nil
}

// readTexts downloads one batch and stores the text of each message in it, in one transaction. Reading the messages
// (parsing them, and extracting text from their attachments, which may run a tool) is spread over a few workers.
func (s *Syncer) readTexts(ctx context.Context, pool *pgxpool.Pool, src Source, batch []udb.TextCandidatesRow) (int, error) {
	contentOf := make(map[uint32]int64, len(batch))
	uids := make([]uint32, 0, len(batch))
	for _, r := range batch {
		contentOf[uint32(r.Uid)] = r.ContentID
		uids = append(uids, uint32(r.Uid))
	}
	bodies, err := src.Bodies(ctx, uids)
	if err != nil {
		return 0, err
	}
	out := make([]textRow, len(bodies))
	known := make([]bool, len(bodies))
	sem := make(chan struct{}, s.cfg.ExtractWorkers)
	var wg sync.WaitGroup
	for i, b := range bodies {
		id, ok := contentOf[b.UID]
		if !ok {
			continue
		}
		known[i] = true
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i] = readText(ctx, s.cfg.Extractor, id, b.Raw)
		}()
	}
	wg.Wait()
	rows := make([]textRow, 0, len(out))
	for i := range out {
		if known[i] {
			rows = append(rows, out[i])
		}
	}
	if err := storeTexts(ctx, pool, rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// textRow is one message's text as the index keeps it.
type textRow struct {
	ID      int64   `json:"id"`
	Body    string  `json:"body_text"`
	Snippet string  `json:"snippet"`
	SHA256  string  `json:"sha256"`
	Note    *string `json:"text_note"`
	// AttachmentText is the names of the attachments and what could be read from them.
	AttachmentText string   `json:"attachment_text"`
	Attachments    []attRow `json:"attachments"`
}

// attRow is one attachment of a message.
type attRow struct {
	Idx      int     `json:"idx"`
	Filename string  `json:"filename"`
	Mime     string  `json:"mime"`
	Size     int64   `json:"size_bytes"`
	Note     *string `json:"text_note"`
	// Text is what was read from the attachment, kept on its own (attachment_texts), and TextSource says how: extract or ocr.
	Text       string `json:"text"`
	TextSource string `json:"text_source"`
	// SHA256 is the hash of the attachment's bytes in hex, for the attachment shelf (06 §7). Empty when it could not be computed.
	SHA256 string `json:"sha256"`
}

// readText turns the raw source of a message into its row. A message that cannot be read at all keeps its place in
// the index with a note, so the pass does not download it again and again.
func readText(ctx context.Context, ex *extract.Extractor, id int64, raw []byte) textRow {
	sum := sha256.Sum256(raw)
	row := textRow{ID: id, SHA256: hex.EncodeToString(sum[:]), Attachments: []attRow{}}
	text, err := mail.PlainText(raw)
	if err != nil {
		note := "unreadable"
		row.Note = &note
		return row
	}
	row.Body = text
	row.Snippet = mail.Snippet(text)
	row.Attachments, row.AttachmentText = readAttachments(ctx, ex, raw)
	return row
}

// maxStoredAttachments is how many attachments of one message are recorded.
const maxStoredAttachments = 100

// readAttachments lists the attachments of a message (not the inline pictures of its HTML), and reads the text of those a
// reader exists for. The second result is their names and their text, together at most mail.MaxText bytes.
func readAttachments(ctx context.Context, ex *extract.Extractor, raw []byte) ([]attRow, string) {
	atts, err := mail.Attachments(raw, extract.MaxInput, func(name, ct string) bool { return extract.KindOf(name, ct) != extract.KindOther })
	if err != nil {
		return []attRow{}, ""
	}
	rows := []attRow{}
	var names, texts []string
	for _, a := range atts {
		if a.Inline || len(rows) >= maxStoredAttachments {
			continue
		}
		r := attRow{Idx: a.Index, Filename: a.Filename, Mime: a.ContentType, Size: a.Size, SHA256: hex.EncodeToString(a.SHA256)}
		names = append(names, a.Filename)
		switch {
		case a.TooLarge:
			note := extract.NoteTooLarge
			r.Note = &note
		case a.Data == nil:
			note := extract.NoteNoExtractor
			r.Note = &note
		default:
			res := ex.Text(ctx, a.Filename, a.ContentType, a.Data)
			if res.Text != "" {
				texts = append(texts, res.Text)
				r.Text, r.TextSource = cleanText(res.Text, maxAttachmentText), "extract"
			} else {
				note := res.Note
				r.Note = &note
			}
		}
		rows = append(rows, r)
	}
	return rows, capText(strings.Join(append(names, texts...), " "), mail.MaxText)
}

// maxAttachmentText is the most text kept for one attachment, and maxMessageAttachmentText for all the attachments of a message.
const (
	maxAttachmentText        = 200_000
	maxMessageAttachmentText = 1_000_000
)

// cleanText makes text fit for the database (no NUL, valid UTF-8) and at most n bytes.
func cleanText(s string, n int) string {
	return capText(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""), n)
}

// capText cuts s to at most n bytes without splitting a character.
func capText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// storeTexts writes the texts of one batch. Only a message that still awaits its text, or whose attachments are still
// to be read, is changed, so a row that went away or was tombstoned meanwhile is left alone. The attachments of a message
// are replaced as a whole.
func storeTexts(ctx context.Context, pool *pgxpool.Pool, rows []textRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	if err := keepOCR(ctx, tx, rows); err != nil {
		return err
	}
	j, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	var updated []int64
	res, err := tx.Query(ctx, `
update contents c set body_text = x.body_text, snippet = x.snippet, sha256 = decode(x.sha256, 'hex'), text_note = x.text_note,
  attachment_text = nullif(x.attachment_text, ''), attachments_read = true, state = 'text'
from jsonb_to_recordset($1::jsonb) as x(id bigint, body_text text, snippet text, sha256 text, text_note text, attachment_text text)
where c.id = x.id and (c.state = 'metadata' or (c.state = 'text' and not c.attachments_read))
returning c.id`, j)
	if err != nil {
		return err
	}
	for res.Next() {
		var id int64
		if err := res.Scan(&id); err != nil {
			res.Close()
			return err
		}
		updated = append(updated, id)
	}
	res.Close()
	if err := res.Err(); err != nil {
		return err
	}
	if len(updated) == 0 {
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, "delete from attachments where content_id = any($1::bigint[])", updated); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
insert into attachments (content_id, idx, filename, mime, size_bytes, text_note, sha256)
select x.id, a.idx, a.filename, a.mime, a.size_bytes, a.text_note, decode(nullif(a.sha256, ''), 'hex')
from jsonb_to_recordset($1::jsonb) as x(id bigint, attachments jsonb)
cross join lateral jsonb_to_recordset(x.attachments) as a(idx int, filename text, mime text, size_bytes bigint, text_note text, sha256 text)
where x.id = any($2::bigint[])`, j, updated); err != nil {
		return err
	}
	// What was read from each attachment, on its own; a message keeps at most maxMessageAttachmentText of it.
	if _, err := tx.Exec(ctx, `
insert into attachment_texts (content_id, idx, source, body)
select id, idx, text_source, text from (
  select x.id, a.idx, a.text_source, a.text,
         sum(length(a.text)) over (partition by x.id order by a.idx) as running
  from jsonb_to_recordset($1::jsonb) as x(id bigint, attachments jsonb)
  cross join lateral jsonb_to_recordset(x.attachments) as a(idx int, text text, text_source text)
  where x.id = any($2::bigint[]) and a.text is not null and btrim(a.text) <> ''
) t where running <= $3`, j, updated, maxMessageAttachmentText); err != nil {
		return fmt.Errorf("storing the text of attachments: %w", err)
	}
	return tx.Commit(ctx)
}

// keepOCR looks, for the messages that are read again, at what OCR already made of their attachments. An attachment that would wait
// for OCR once more keeps OCR's decision: a note other than "waiting for OCR" ("OCR found no text", "OCR failed", "too small to hold
// text" for a logo, "took too long", "too large") stays as it was, and text that OCR read is carried over from attachment_texts, so
// that it is stored again with the message and OCR does not run on it twice. Reading a message again (migrations 00011, 00017 and
// 00024 ask for it) must not send every scan through OCR again. A scan whose OCR text was read before attachment_texts existed has
// no note and no stored text: it waits for OCR once more, which is how its text comes to be kept on its own.
func keepOCR(ctx context.Context, tx pgx.Tx, rows []textRow) error {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		for _, a := range r.Attachments {
			if a.Note != nil && *a.Note == extract.NoteNeedsOCR {
				ids = append(ids, r.ID)
				break
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	res, err := tx.Query(ctx, `select a.content_id, a.idx, a.text_note, t.body from attachments a
join contents c on c.id = a.content_id
left join attachment_texts t on t.content_id = a.content_id and t.idx = a.idx and t.source = 'ocr'
where a.content_id = any($1::bigint[]) and c.state = 'text' and a.text_note is distinct from $2`, ids, extract.NoteNeedsOCR)
	if err != nil {
		return err
	}
	type key struct {
		id  int64
		idx int
	}
	type decided struct {
		note *string
		text *string
	}
	done := map[key]decided{}
	for res.Next() {
		var k key
		var d decided
		if err := res.Scan(&k.id, &k.idx, &d.note, &d.text); err != nil {
			res.Close()
			return err
		}
		if d.note == nil && d.text == nil {
			continue // read by OCR before the text was kept: read again
		}
		done[k] = d
	}
	res.Close()
	if err := res.Err(); err != nil {
		return err
	}
	for i := range rows {
		for j := range rows[i].Attachments {
			a := &rows[i].Attachments[j]
			if a.Note == nil || *a.Note != extract.NoteNeedsOCR {
				continue
			}
			d, ok := done[key{rows[i].ID, a.Idx}]
			if !ok {
				continue
			}
			a.Note = d.note
			if d.text != nil {
				a.Text, a.TextSource = *d.text, "ocr"
				rows[i].AttachmentText = capText(strings.TrimSpace(rows[i].AttachmentText+" "+*d.text), mail.MaxText)
			}
		}
	}
	return nil
}
