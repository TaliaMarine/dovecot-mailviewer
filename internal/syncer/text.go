package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"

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
func (s *Syncer) textPass(ctx context.Context, pool *pgxpool.Pool, q *udb.Queries, mailboxID, validity int64, src Source) (int, error) {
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

// readTexts downloads one batch and stores the text of each message in it, in one transaction.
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
	out := make([]textRow, 0, len(bodies))
	for _, b := range bodies {
		if id, ok := contentOf[b.UID]; ok {
			out = append(out, readText(id, b.Raw))
		}
	}
	if err := storeTexts(ctx, pool, out); err != nil {
		return 0, err
	}
	return len(out), nil
}

// textRow is one message's text as the index keeps it.
type textRow struct {
	ID      int64   `json:"id"`
	Body    string  `json:"body_text"`
	Snippet string  `json:"snippet"`
	SHA256  string  `json:"sha256"`
	Note    *string `json:"text_note"`
}

// readText turns the raw source of a message into its row. A message that cannot be read at all keeps its place in
// the index with a note, so the pass does not download it again and again.
func readText(id int64, raw []byte) textRow {
	sum := sha256.Sum256(raw)
	row := textRow{ID: id, SHA256: hex.EncodeToString(sum[:])}
	text, err := mail.PlainText(raw)
	if err != nil {
		note := "unreadable"
		row.Note = &note
		return row
	}
	row.Body = text
	row.Snippet = mail.Snippet(text)
	return row
}

// storeTexts writes the texts of one batch. Only a message that still awaits its text is changed, so a row that
// went away or was tombstoned meanwhile is left alone.
func storeTexts(ctx context.Context, pool *pgxpool.Pool, rows []textRow) error {
	if len(rows) == 0 {
		return nil
	}
	j, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `
update contents c set body_text = x.body_text, snippet = x.snippet, sha256 = decode(x.sha256, 'hex'), text_note = x.text_note,
  state = 'text'
from jsonb_to_recordset($1::jsonb) as x(id bigint, body_text text, snippet text, sha256 text, text_note text)
where c.id = x.id and c.state = 'metadata'`, j)
	return err
}
