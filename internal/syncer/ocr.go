package syncer

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
)

// OCR (docs/spec/04 §3, G-18): the text of pictures, and of PDFs that are scans. It is slow, so it is not part of the
// text pass: the text pass records an attachment that only OCR can read with the note "waiting for OCR", and this job
// finds those, fetches their messages again (attachments are not kept), reads them with tesseract, and adds the text to
// the message's search text. One job runs at a time, whoever's it is, so OCR never takes more than one core.

// OCRQueue is the River queue of the OCR jobs: one worker, so one tesseract at a time.
const OCRQueue = "ocr"

// ocrBatch is how many messages are fetched together. Their sources are all in memory at once.
const ocrBatch = 8

// maxOCRText is how many characters of OCR text a message may add to its search text.
const maxOCRText = 200_000

// OCRArgs reads the waiting attachments of one user.
type OCRArgs struct {
	UserID int64 `json:"user_id"`
}

func (OCRArgs) Kind() string { return "ocr_user" }

func (OCRArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: OCRQueue, MaxAttempts: 3, UniqueOpts: unique()}
}

type ocrWorker struct {
	river.WorkerDefaults[OCRArgs]
	sy  *Syncer
	log *slog.Logger
}

func (w *ocrWorker) Timeout(*river.Job[OCRArgs]) time.Duration { return LongJob }

func (w *ocrWorker) Work(ctx context.Context, job *river.Job[OCRArgs]) error {
	n, err := w.sy.OCR(ctx, job.Args.UserID)
	if n > 0 {
		w.log.InfoContext(ctx, "OCR", "user", job.Args.UserID, "attachments", n)
	}
	if err != nil && permanent(err) {
		return river.JobCancel(err)
	}
	return err
}

// OCREnabled reports whether this syncer can read pictures.
func (s *Syncer) OCREnabled() bool { return s.cfg.OCR != nil }

// EnqueueOCR queues the reading of a user's waiting attachments. Nothing is queued when OCR is off.
func (s *Syncer) EnqueueOCR(ctx context.Context, c *river.Client[pgx.Tx], userID int64) error {
	if !s.OCREnabled() {
		return nil
	}
	_, err := c.Insert(ctx, OCRArgs{UserID: userID}, nil)
	return err
}

type ocrTarget struct {
	contentID   int64
	mailbox     string
	uidvalidity uint32
	uid         uint32
}

type ocrWanted struct {
	idx      int
	filename string
	mime     string
}

// OCR reads every attachment of the user that waits for it, newest messages first, and returns how many it finished.
// A message that cannot be fetched (it is gone from the server, or its folder was reset) is left waiting and not tried
// again in this run.
func (s *Syncer) OCR(ctx context.Context, userID int64) (done int, err error) {
	if s.cfg.OCR == nil {
		return 0, nil
	}
	pool, err := s.users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	tried := []int64{}
	for ctx.Err() == nil {
		targets, err := ocrTargets(ctx, pool, tried)
		if err != nil {
			return done, err
		}
		if len(targets) == 0 {
			return done, nil
		}
		byMailbox := map[string][]ocrTarget{}
		var order []string
		for _, t := range targets {
			tried = append(tried, t.contentID)
			if _, ok := byMailbox[t.mailbox]; !ok {
				order = append(order, t.mailbox)
			}
			byMailbox[t.mailbox] = append(byMailbox[t.mailbox], t)
		}
		for _, name := range order {
			group := byMailbox[name]
			// The messages are fetched while holding the person's one IMAP connection, and read after letting it go: OCR takes
			// minutes, and everything else that needs the mail server (the folder passes, the folder list) waits for that
			// connection.
			var bodies []imap.Body
			byUID := map[uint32]ocrTarget{}
			err := s.conn.Do(ctx, userID, func(src Source) error {
				st, err := src.Examine(ctx, name)
				if err != nil {
					return err
				}
				var uids []uint32
				for _, t := range group {
					if t.uidvalidity != st.UIDValidity {
						continue // the folder was reset; the next pass over it will sort out its messages
					}
					uids = append(uids, t.uid)
					byUID[t.uid] = t
				}
				if len(uids) == 0 {
					return nil
				}
				bodies, err = src.Bodies(ctx, uids)
				return err
			})
			if err != nil {
				return done, err
			}
			n, err := s.ocrBodies(ctx, pool, userID, bodies, byUID, done)
			done += n
			if err != nil {
				return done, err
			}
		}
	}
	return done, ctx.Err()
}

// ocrTargets finds a live copy of each of the next messages that have an attachment waiting, newest first.
func ocrTargets(ctx context.Context, pool *pgxpool.Pool, tried []int64) ([]ocrTarget, error) {
	rows, err := pool.Query(ctx, `
select distinct on (a.content_id) a.content_id, m.name, l.uidvalidity, l.uid
from attachments a
join message_locations l on l.content_id = a.content_id and l.expunged_at is null
join mailboxes m on m.id = l.mailbox_id and m.gone_at is null and not m.excluded
where a.text_note = $1 and not (a.content_id = any($2::bigint[]))
order by a.content_id desc, l.mailbox_id, l.uid
limit $3`, extract.NoteNeedsOCR, tried, ocrBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ocrTarget
	for rows.Next() {
		var t ocrTarget
		if err := rows.Scan(&t.contentID, &t.mailbox, &t.uidvalidity, &t.uid); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ocrMessage reads the waiting attachments of one message and stores what it finds.
func (s *Syncer) ocrMessage(ctx context.Context, pool *pgxpool.Pool, id int64, raw []byte) (int, error) {
	rows, err := pool.Query(ctx, `select idx, filename, mime from attachments where content_id = $1 and text_note = $2 order by idx`,
		id, extract.NoteNeedsOCR)
	if err != nil {
		return 0, err
	}
	waiting := map[int]ocrWanted{}
	for rows.Next() {
		var w ocrWanted
		if err := rows.Scan(&w.idx, &w.filename, &w.mime); err != nil {
			rows.Close()
			return 0, err
		}
		waiting[w.idx] = w
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(waiting) == 0 {
		return 0, err
	}
	atts, err := mail.Attachments(raw, extract.MaxInput, func(name, ct string) bool {
		k := extract.KindOf(name, ct)
		return k == extract.KindImage || k == extract.KindPDF
	})
	if err != nil {
		return 0, nil // the message cannot be read now; it stays waiting
	}
	done := 0
	for _, a := range atts {
		w, ok := waiting[a.Index]
		if !ok || a.Inline {
			continue
		}
		var res extract.Result
		switch {
		case a.TooLarge:
			res = extract.Result{Note: extract.NoteTooLarge}
		case a.Data == nil:
			res = extract.Result{Note: extract.NoteNoExtractor}
		default:
			res = s.cfg.OCR.Text(ctx, w.filename, w.mime, a.Data)
		}
		if ctx.Err() != nil {
			return done, ctx.Err() // a stopped run is not a timeout of the attachment; it stays waiting
		}
		if err := storeOCR(ctx, pool, id, a.Index, res); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// storeOCR records the result of reading one attachment: its text joins the message's attachment text (and so its search
// vectors, by the trigger), or its note says why there is none. A result is stored only while the attachment is still
// waiting, so a message re-read by the text pass in the meantime keeps what that pass wrote.
func storeOCR(ctx context.Context, pool *pgxpool.Pool, id int64, idx int, res extract.Result) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	var note *string
	if res.Text == "" {
		n := res.Note
		if n == "" {
			n = extract.NoteOCRNothing
		}
		note = &n
	}
	tag, err := tx.Exec(ctx, `update attachments set text_note = $3 where content_id = $1 and idx = $2 and text_note = $4`,
		id, idx, note, extract.NoteNeedsOCR)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 && res.Text != "" {
		text := strings.ToValidUTF8(strings.ReplaceAll(res.Text, "\x00", ""), "")
		if _, err := tx.Exec(ctx, `insert into attachment_texts (content_id, idx, source, body) values ($1, $2, 'ocr', $3)
on conflict (content_id, idx) do update set source = 'ocr', body = excluded.body`, id, idx, capText(text, maxAttachmentText)); err != nil {
			return fmt.Errorf("storing OCR text on its own: %w", err)
		}
		if _, err := tx.Exec(ctx, `update contents set attachment_text = left(coalesce(attachment_text, '') || ' ' || $2, $3) where id = $1`,
			id, text, maxOCRText); err != nil {
			return fmt.Errorf("storing OCR text: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ocrBodies reads the waiting attachments of the fetched messages, a few messages at a time (Config.OCRParallel): each reader
// is one process on one thread, so the pod's other cores would otherwise be idle. It returns how many attachments were finished
// and the first error. already is how many were finished before, for the progress line.
func (s *Syncer) ocrBodies(ctx context.Context, pool *pgxpool.Pool, userID int64, bodies []imap.Body, byUID map[uint32]ocrTarget, already int) (int, error) {
	workers := max(1, s.cfg.OCRParallel)
	var (
		mu       sync.Mutex
		total    int
		firstErr error
		wg       sync.WaitGroup
	)
	sem := make(chan struct{}, workers)
	for _, b := range bodies {
		t, ok := byUID[b.UID]
		if !ok {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			n, err := s.ocrMessage(ctx, pool, t.contentID, b.Raw)
			mu.Lock()
			defer mu.Unlock()
			before := already + total
			total += n
			if n > 0 && (already+total)/50 != before/50 {
				s.cfg.Log.Info("OCR progress", "user", userID, "attachments", already+total)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}()
	}
	wg.Wait()
	return total, firstErr
}
