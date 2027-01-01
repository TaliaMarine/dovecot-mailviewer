package syncer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/jobs"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// Exports (docs/spec/09): a selection of the person's own mail written to a file by a job, kept for a while, and downloaded
// through the app. Never the whole mailbox: a selection is a search, a lens, a tag or a list of messages, and it is limited.
// The messages themselves are fetched from the mail server again (the index holds their text, not their bytes), and they are
// written one at a time, so that nothing the size of the export is ever held in memory.

// Errors.
var (
	// ErrExportFormat means the format is not one this writes.
	ErrExportFormat = errors.New("syncer: unknown export format")
	// ErrExportEmpty means the selection matches nothing.
	ErrExportEmpty = errors.New("syncer: the selection matches no messages")
	// ErrExportTooLarge means the selection matches more than one export may hold.
	ErrExportTooLarge = errors.New("syncer: the selection is larger than an export may be")
	// ErrExportNotFound means there is no such export.
	ErrExportNotFound = errors.New("syncer: there is no such export")
	// ErrExportNotReady means the export is not finished.
	ErrExportNotReady = errors.New("syncer: the export is not ready")
	// ErrExportExpired means the export's file is gone.
	ErrExportExpired = errors.New("syncer: the export has expired")
)

// ExportQueue is the River queue of the export jobs. Only processes that run the export role work it.
const ExportQueue = "export"

// Export limits and defaults.
const (
	DefaultExportTTL = 72 * time.Hour
	DefaultExportMax = 50_000
	// exportBatchBytes and exportBatchCount bound how many messages are fetched from the server together.
	exportBatchBytes = 16 << 20
	exportBatchCount = 100
)

// ExportInfo is an export as the person sees it.
type ExportInfo struct {
	ID         int64
	Format     string
	Selection  search.Selection
	Options    ExportOptions
	State      string // queued, running, done or failed
	Total      int
	Done       int
	Missing    int
	Filename   string
	Size       int64
	Error      string
	CreatedAt  time.Time
	FinishedAt *time.Time
	ExpiresAt  time.Time
}

// ExportEnqueuer queues the job that writes an export.
type ExportEnqueuer func(ctx context.Context, userID, exportID int64) error

// Exports makes, lists and serves exports. Files are kept in one directory, opened as an os.Root so that no name can reach
// outside it, with a folder for each person.
type Exports struct {
	Sy      *Syncer
	Dir     string
	TTL     time.Duration // how long an export is kept. Default 72 hours.
	Max     int           // the most messages one export may hold. Default 50,000.
	PDFMax  int           // the most messages one PDF may hold. Default ExportPDFMax.
	Enqueue ExportEnqueuer
	Log     *slog.Logger

	root *os.Root
}

// Open prepares the directory. It is an error if it cannot be made or written.
func (e *Exports) Open() error {
	if e.Dir == "" {
		return errors.New("syncer: no export directory")
	}
	if e.TTL <= 0 {
		e.TTL = DefaultExportTTL
	}
	if e.Max <= 0 {
		e.Max = DefaultExportMax
	}
	if e.PDFMax <= 0 {
		e.PDFMax = ExportPDFMax
	}
	if e.Log == nil {
		e.Log = slog.Default()
	}
	if err := os.MkdirAll(e.Dir, 0o700); err != nil {
		return err
	}
	r, err := os.OpenRoot(e.Dir)
	if err != nil {
		return err
	}
	e.root = r
	return nil
}

// Close releases the directory.
func (e *Exports) Close() {
	if e.root != nil {
		_ = e.root.Close()
	}
}

func userDir(userID int64) string { return "u" + strconv.FormatInt(userID, 10) }

func (e *Exports) searchSvc() *search.Service { return &search.Service{Users: e.Sy.users} }

// Create checks a selection and queues the job that writes it, with the format's default options.
func (e *Exports) Create(ctx context.Context, userID int64, sel search.Selection, format string) (ExportInfo, error) {
	return e.CreateWith(ctx, userID, sel, format, ExportOptions{})
}

// CreateWith is Create with the options the person chose for the format.
func (e *Exports) CreateWith(ctx context.Context, userID int64, sel search.Selection, format string, opts ExportOptions) (ExportInfo, error) {
	if _, ok := ExportFormats[format]; !ok {
		return ExportInfo{}, ErrExportFormat
	}
	opts, err := checkOptions(format, opts)
	if err != nil {
		return ExportInfo{}, err
	}
	ids, err := e.searchSvc().SelectionIDs(ctx, userID, sel, e.Max)
	switch {
	case errors.Is(err, search.ErrSelectionTooLarge):
		return ExportInfo{}, ErrExportTooLarge
	case err != nil:
		return ExportInfo{}, err
	case len(ids) == 0:
		return ExportInfo{}, ErrExportEmpty
	case format == "pdf" && len(ids) > e.PDFMax:
		return ExportInfo{}, ErrExportFormatLimit
	}
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return ExportInfo{}, err
	}
	e.sweep(ctx, pool, userID)
	raw, _ := json.Marshal(sel)
	rawOpts, _ := json.Marshal(opts)
	var id int64
	if err := pool.QueryRow(ctx, `insert into exports (format, selection, options, total, expires_at) values ($1, $2, $3, $4, now() + $5::interval) returning id`,
		format, raw, rawOpts, len(ids), fmt.Sprintf("%d seconds", int(e.TTL.Seconds()))).Scan(&id); err != nil {
		return ExportInfo{}, err
	}
	if err := e.Enqueue(ctx, userID, id); err != nil {
		_, _ = pool.Exec(context.WithoutCancel(ctx), `update exports set state = 'failed', error = 'the export could not be queued' where id = $1`, id)
		return ExportInfo{}, err
	}
	return e.Get(ctx, userID, id)
}

const exportCols = `id, format, selection, options, state, total, done, missing, coalesce(filename, ''), coalesce(size_bytes, 0), coalesce(error, ''), created_at, finished_at, expires_at`

func scanExport(row pgx.Row) (ExportInfo, error) {
	var x ExportInfo
	var raw, opts []byte
	err := row.Scan(&x.ID, &x.Format, &raw, &opts, &x.State, &x.Total, &x.Done, &x.Missing, &x.Filename, &x.Size, &x.Error, &x.CreatedAt, &x.FinishedAt, &x.ExpiresAt)
	if err == nil {
		_ = json.Unmarshal(raw, &x.Selection)
		_ = json.Unmarshal(opts, &x.Options)
	}
	return x, err
}

// Get returns one export.
func (e *Exports) Get(ctx context.Context, userID, id int64) (ExportInfo, error) {
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return ExportInfo{}, err
	}
	x, err := scanExport(pool.QueryRow(ctx, `select `+exportCols+` from exports where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ExportInfo{}, ErrExportNotFound
	}
	return x, err
}

// List returns the most recent exports, newest first.
func (e *Exports) List(ctx context.Context, userID int64, limit int) ([]ExportInfo, error) {
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	e.sweep(ctx, pool, userID)
	rows, err := pool.Query(ctx, `select `+exportCols+` from exports order by created_at desc, id desc limit $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExportInfo{}
	for rows.Next() {
		x, err := scanExport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// storedName is where a finished export's file is, relative to the export directory.
func (e *Exports) storedPath(ctx context.Context, pool *pgxpool.Pool, userID, id int64) (string, error) {
	var stored *string
	if err := pool.QueryRow(ctx, `select stored_name from exports where id = $1`, id).Scan(&stored); err != nil {
		return "", err
	}
	if stored == nil || *stored == "" {
		return "", ErrExportNotReady
	}
	return path.Join(userDir(userID), *stored), nil
}

// OpenFile opens a finished export for download. The caller closes it.
func (e *Exports) OpenFile(ctx context.Context, userID, id int64) (*os.File, ExportInfo, error) {
	x, err := e.Get(ctx, userID, id)
	if err != nil {
		return nil, x, err
	}
	if x.State != "done" {
		return nil, x, ErrExportNotReady
	}
	if time.Now().After(x.ExpiresAt) {
		return nil, x, ErrExportExpired
	}
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return nil, x, err
	}
	rel, err := e.storedPath(ctx, pool, userID, id)
	if err != nil {
		return nil, x, err
	}
	f, err := e.root.Open(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, x, ErrExportExpired
	}
	return f, x, err
}

// Delete removes an export and its file.
func (e *Exports) Delete(ctx context.Context, userID, id int64) error {
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return err
	}
	var stored *string
	err = pool.QueryRow(ctx, `delete from exports where id = $1 returning stored_name`, id).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrExportNotFound
	}
	if err != nil {
		return err
	}
	if stored != nil && *stored != "" {
		_ = e.root.Remove(path.Join(userDir(userID), *stored))
	}
	return nil
}

// sweep removes the person's exports that have expired, and their files.
func (e *Exports) sweep(ctx context.Context, pool *pgxpool.Pool, userID int64) {
	rows, err := pool.Query(ctx, `delete from exports where expires_at < now() returning stored_name`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var stored *string
		if rows.Scan(&stored) == nil && stored != nil && *stored != "" {
			_ = e.root.Remove(path.Join(userDir(userID), *stored))
		}
	}
}

// ---- the job -------------------------------------------------------------------------------------------------------------

// ExportArgs writes one export.
type ExportArgs struct {
	UserID   int64 `json:"user_id"`
	ExportID int64 `json:"export_id"`
}

func (ExportArgs) Kind() string { return "export_run" }

// An export is not retried: a second attempt would only repeat the first one's work, and the person sees the failure.
func (ExportArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: ExportQueue, MaxAttempts: 1}
}

type exportWorker struct {
	river.WorkerDefaults[ExportArgs]
	e *Exports
}

func (w *exportWorker) Timeout(*river.Job[ExportArgs]) time.Duration { return LongJob }

func (w *exportWorker) Work(ctx context.Context, job *river.Job[ExportArgs]) error {
	return w.e.Run(ctx, job.Args.UserID, job.Args.ExportID)
}

// InstallExport adds the export job and its queue to a job client's options. Only an instance that runs the export role starts
// them, and it must be the instance that serves the downloads, since the files are on its disk.
func (e *Exports) InstallExport(o *jobs.Options) {
	o.ExportWorkers = func(w *river.Workers) { river.AddWorker(w, &exportWorker{e: e}) }
	o.ExportQueues = map[string]river.QueueConfig{ExportQueue: {MaxWorkers: 2}}
}

// EnqueueExport is the enqueuer that uses a River client.
func EnqueueExport(c *river.Client[pgx.Tx]) ExportEnqueuer {
	return func(ctx context.Context, userID, exportID int64) error {
		_, err := c.Insert(ctx, ExportArgs{UserID: userID, ExportID: exportID}, nil)
		return err
	}
}

// fail records why an export could not be written, and removes what was written.
func (e *Exports) fail(ctx context.Context, pool *pgxpool.Pool, userID, id int64, rel string, cause error) {
	e.Log.Warn("export failed", "user", userID, "export", id, "error", cause)
	if rel != "" {
		_ = e.root.Remove(rel)
	}
	msg := "the export could not be written"
	if errors.Is(cause, ErrExportTooLarge) {
		msg = fmt.Sprintf("the selection holds more than %d messages", e.Max)
	} else if errors.Is(cause, ErrExportFormatLimit) {
		msg = fmt.Sprintf("a PDF holds at most %d messages", ExportPDFMax)
	} else if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled) {
		msg = "the export was interrupted"
	}
	_, _ = pool.Exec(context.WithoutCancel(ctx), `update exports set state = 'failed', error = $2, finished_at = now() where id = $1`, id, msg)
}

type mailboxKey struct {
	name        string
	uidvalidity uint32
}

// Run writes an export: it goes through the selection oldest first, fetches the messages a few at a time, and writes each one.
func (e *Exports) Run(ctx context.Context, userID, id int64) error {
	pool, err := e.Sy.users.For(ctx, userID)
	if err != nil {
		return err
	}
	x, err := e.Get(ctx, userID, id)
	if err != nil {
		return nil // deleted before it ran
	}
	if x.State == "done" {
		return nil
	}
	if _, err := pool.Exec(ctx, `update exports set state = 'running', done = 0, missing = 0, error = null where id = $1`, id); err != nil {
		return err
	}
	ids, err := e.searchSvc().SelectionIDs(ctx, userID, x.Selection, e.Max)
	if err != nil {
		e.fail(ctx, pool, userID, id, "", mapSelectionError(err))
		return nil
	}
	if _, err := pool.Exec(ctx, `update exports set total = $2 where id = $1`, id, len(ids)); err != nil {
		return err
	}

	if err := ignoreExist(e.root.Mkdir(userDir(userID), 0o700)); err != nil {
		e.fail(ctx, pool, userID, id, "", err)
		return nil
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	ext := ExportFormats[x.Format].Ext
	stored := fmt.Sprintf("%d-%s%s", id, hex.EncodeToString(rnd[:]), ext)
	rel := path.Join(userDir(userID), stored)
	file, err := e.root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		e.fail(ctx, pool, userID, id, "", err)
		return nil
	}
	if x.Format == "pdf" && len(ids) > e.PDFMax {
		_ = file.Close()
		e.fail(ctx, pool, userID, id, rel, ErrExportFormatLimit)
		return nil
	}
	w, err := newExportWriter(x.Format, file, writerEnv{Opts: x.Options, Sel: x.Selection, Now: time.Now(), Spool: e.spool(userID)})
	if err != nil {
		_ = file.Close()
		e.fail(ctx, pool, userID, id, rel, err)
		return nil
	}
	// A writer with scratch files lets them go when the export fails.
	abort := func() {
		if a, ok := w.(aborter); ok {
			a.abort()
		}
	}

	done, missing := 0, 0
	for start := 0; start < len(ids); start += 200 {
		if err := ctx.Err(); err != nil {
			abort()
			_ = file.Close()
			e.fail(ctx, pool, userID, id, rel, err)
			return nil
		}
		chunk := ids[start:min(start+200, len(ids))]
		rows, err := e.rowsFor(ctx, pool, chunk)
		if err != nil {
			abort()
			_ = file.Close()
			e.fail(ctx, pool, userID, id, rel, err)
			return nil
		}
		missing += len(chunk) - len(rows)
		written, lost, err := e.writeRows(ctx, userID, w, x.Format, rows)
		done += written
		missing += lost
		if err != nil {
			abort()
			_ = file.Close()
			e.fail(ctx, pool, userID, id, rel, err)
			return nil
		}
		_, _ = pool.Exec(ctx, `update exports set done = $2, missing = $3 where id = $1`, id, done, missing)
	}
	if err := w.close(); err != nil {
		abort()
		_ = file.Close()
		e.fail(ctx, pool, userID, id, rel, err)
		return nil
	}
	if err := file.Close(); err != nil {
		e.fail(ctx, pool, userID, id, rel, err)
		return nil
	}
	st, err := e.root.Stat(rel)
	if err != nil {
		e.fail(ctx, pool, userID, id, rel, err)
		return nil
	}
	name := "franking-export-" + time.Now().UTC().Format("20060102-150405") + ext
	_, err = pool.Exec(ctx, `update exports set state = 'done', done = $2, missing = $3, filename = $4, stored_name = $5, size_bytes = $6, finished_at = now() where id = $1`,
		id, done, missing, name, stored, st.Size())
	e.Log.Info("export written", "user", userID, "export", id, "format", x.Format, "messages", done, "missing", missing, "bytes", st.Size())
	return err
}

func mapSelectionError(err error) error {
	if errors.Is(err, search.ErrSelectionTooLarge) {
		return ErrExportTooLarge
	}
	return err
}

func ignoreExist(err error) error {
	if err == nil || errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

// rowsFor reads the metadata of some messages, oldest first, with the folder to fetch each one from.
func (e *Exports) rowsFor(ctx context.Context, pool *pgxpool.Pool, ids []int64) ([]exportRow, error) {
	rows, err := pool.Query(ctx, `
select c.id, c.sent_at, c.received_at, coalesce(c.subject, ''), coalesce(c.from_name, ''), coalesce(c.from_addr, ''), c.to_addrs, coalesce(c.message_id, ''),
  coalesce(c.size_bytes, 0), loc.mailbox, loc.delimiter, loc.flags, loc.uidvalidity, loc.uid,
  coalesce((select array_agg(t.name order by lower(t.name)) from content_tags ct join tags t on t.id = ct.tag_id where ct.content_id = c.id), '{}')
from contents c
join lateral (
  select m.name as mailbox, coalesce(m.delimiter, '') as delimiter, l.flags, l.uidvalidity, l.uid
  from message_locations l join mailboxes m on m.id = l.mailbox_id
  where l.content_id = c.id and l.expunged_at is null and not m.excluded
  order by m.name = 'INBOX' desc, l.internal_date desc limit 1
) loc on true
where c.id = any($1::bigint[]) order by c.received_at, c.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exportRow
	for rows.Next() {
		var r exportRow
		var toRaw []byte
		var uv, uid int64
		if err := rows.Scan(&r.ID, &r.SentAt, &r.ReceivedAt, &r.Subject, &r.FromName, &r.FromAddr, &toRaw, &r.MessageID, &r.SizeBytes, &r.Mailbox, &r.Delimiter, &r.Flags, &uv, &uid, &r.Tags); err != nil {
			return nil, err
		}
		r.uidvalidity, r.uid = uint32(uv), uint32(uid)
		var to []struct {
			Name string `json:"name"`
			Addr string `json:"addr"`
		}
		_ = json.Unmarshal(toRaw, &to)
		for _, a := range to {
			if a.Name != "" {
				r.To = append(r.To, a.Name+" <"+a.Addr+">")
			} else {
				r.To = append(r.To, a.Addr)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// writeRows writes the messages of one chunk. For the formats that carry the messages they are fetched from the server a few
// at a time (by count and by size), and a message the server no longer has is counted as lost and left out.
func (e *Exports) writeRows(ctx context.Context, userID int64, w exportWriter, format string, rows []exportRow) (written, lost int, err error) {
	if !needsRaw(format) {
		for _, r := range rows {
			if err := w.add(r, nil); err != nil {
				return written, lost, err
			}
			written++
		}
		return written, lost, nil
	}
	for len(rows) > 0 {
		n, bytes := 0, int64(0)
		for n < len(rows) && n < exportBatchCount && (n == 0 || bytes+rows[n].SizeBytes <= exportBatchBytes) {
			bytes += rows[n].SizeBytes
			n++
		}
		batch := rows[:n]
		rows = rows[n:]
		raws, err := e.fetchRaw(ctx, userID, batch)
		if err != nil {
			return written, lost, err
		}
		for _, r := range batch {
			raw, ok := raws[fetchKey{mailboxKey{r.Mailbox, r.uidvalidity}, r.uid}]
			if !ok {
				lost++
				continue
			}
			if err := w.add(r, raw); err != nil {
				return written, lost, err
			}
			written++
		}
	}
	return written, lost, nil
}

type fetchKey struct {
	box mailboxKey
	uid uint32
}

// fetchRaw fetches the sources of some messages from the mail server, folder by folder. The connection is held only for the
// fetching: the writing happens after it is let go.
func (e *Exports) fetchRaw(ctx context.Context, userID int64, batch []exportRow) (map[fetchKey][]byte, error) {
	byBox := map[mailboxKey][]uint32{}
	var order []mailboxKey
	for _, r := range batch {
		k := mailboxKey{r.Mailbox, r.uidvalidity}
		if _, ok := byBox[k]; !ok {
			order = append(order, k)
		}
		byBox[k] = append(byBox[k], r.uid)
	}
	out := map[fetchKey][]byte{}
	err := e.Sy.conn.Do(ctx, userID, func(src Source) error {
		for _, k := range order {
			st, err := src.Examine(ctx, k.name)
			if err != nil {
				return err
			}
			if st.UIDValidity != k.uidvalidity {
				continue // the folder was renumbered since the index was made: its messages are lost to this export
			}
			bodies, err := src.Bodies(ctx, byBox[k])
			if err != nil {
				return err
			}
			for _, b := range bodies {
				out[fetchKey{k, b.UID}] = b.Raw
			}
		}
		return nil
	})
	return out, err
}

// ExportErrFormat is the error for an unknown format, for the API to recognise.
func ExportErrFormat() error { return ErrExportFormat }

// ExportContentType is the media type a format is served as.
func ExportContentType(format string) string { return ExportFormats[format].Type }

// Download opens a finished export for reading.
func (e *Exports) Download(ctx context.Context, userID, id int64) (io.ReadCloser, ExportInfo, error) {
	f, x, err := e.OpenFile(ctx, userID, id)
	if err != nil {
		return nil, x, err
	}
	return f, x, nil
}
