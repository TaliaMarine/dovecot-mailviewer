package syncer

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/extract"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mail"
)

// Attachments zip (docs/spec/09 §1, EXP-8): the attachments of the selected messages, one entry for each distinct file. Files
// are the same when their content is the same (SHA-256), whatever they are called and however many messages carried them.
// _index.csv, the last entry, has one row for every attachment of every message, so that each message that carried a file can
// be found, and says what was done with it. An attachment over the size cap (extract.MaxInput, 20 MiB, the cap the text pass has)
// is not written: its row says so. Pictures that the message's HTML shows inline (a logo, a signature) are not attachments a
// person would look for, and are left out the same way.
//
// Memory: the messages are handled one at a time, and each file is written to the zip at once. What is kept for the whole export
// is a map from the hash of each distinct file to its name, and the index, which is spooled to a scratch file.

const attachmentIndexName = "_index.csv"

var attachmentIndexHeader = []string{"file", "sha256", "size_bytes", "attachment_name", "content_type", "result", "message_id", "date", "from", "subject", "folder", "message_id_header"}

type attachExport struct {
	zw     *zip.Writer
	layout string
	spool  *spoolFile
	idx    *csv.Writer
	names  *zipExport          // names the folder of a message
	seen   map[[32]byte]string // the hash of each file written -> its entry
	used   map[string]bool     // entries taken, lower case
	files  int
}

func newAttachmentsZip(w io.Writer, env writerEnv) (*attachExport, error) {
	sp, err := env.Spool()
	if err != nil {
		return nil, err
	}
	a := &attachExport{
		zw: zip.NewWriter(w), layout: env.Opts.Layout, spool: sp, idx: csv.NewWriter(sp), names: &zipExport{used: map[string]bool{}},
		seen: map[[32]byte]string{}, used: map[string]bool{strings.ToLower(attachmentIndexName): true},
	}
	if a.layout == "" {
		a.layout = LayoutFlat
	}
	if err := a.idx.Write(attachmentIndexHeader); err != nil {
		sp.Discard()
		return nil, err
	}
	return a, nil
}

// entryName is a name that nothing in the zip has yet: name, or name-2.ext, name-3.ext ...
func (a *attachExport) entryName(dir, name string) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	cand := path.Join(dir, name)
	for i := 2; a.used[strings.ToLower(cand)]; i++ {
		cand = path.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
	}
	a.used[strings.ToLower(cand)] = true
	return cand
}

func (a *attachExport) add(r exportRow, raw []byte) error {
	dir := ""
	if a.layout == LayoutByMessage {
		dir = strings.TrimSuffix(a.names.emlName(r), ".eml")
	}
	row := func(file, sum string, size int64, name, ctype, result string) error {
		return a.idx.Write([]string{
			file, sum, strconv.FormatInt(size, 10), safeCell(name), safeCell(ctype), result, strconv.FormatInt(r.ID, 10), dateOf(r),
			safeCell(r.FromAddr), safeCell(r.Subject), safeCell(r.Mailbox), safeCell(r.MessageID),
		})
	}
	atts, err := mail.Attachments(raw, extract.MaxInput, func(string, string) bool { return true })
	if err != nil {
		return row("", "", 0, "", "", "the message could not be read, so its attachments were not looked at")
	}
	for _, at := range atts {
		switch {
		case at.Inline:
			if err := row("", "", at.Size, at.Filename, at.ContentType, "left out: a picture shown inside the message"); err != nil {
				return err
			}
		case at.TooLarge:
			if err := row("", "", at.Size, at.Filename, at.ContentType, fmt.Sprintf("skipped: larger than %d MB", extract.MaxInput>>20)); err != nil {
				return err
			}
		default:
			sum := sha256.Sum256(at.Data)
			hexSum := hex.EncodeToString(sum[:])
			if file, ok := a.seen[sum]; ok {
				if err := row(file, hexSum, at.Size, at.Filename, at.ContentType, "same file as one already in the zip"); err != nil {
					return err
				}
				continue
			}
			file := a.entryName(dir, at.Filename)
			w, err := a.zw.CreateHeader(&zip.FileHeader{Name: file, Method: zip.Deflate, Modified: r.ReceivedAt})
			if err != nil {
				return err
			}
			if _, err := w.Write(at.Data); err != nil {
				return err
			}
			a.seen[sum] = file
			a.files++
			if err := row(file, hexSum, at.Size, at.Filename, at.ContentType, "saved"); err != nil {
				return err
			}
		}
	}
	if len(atts) >= mail.MaxAttachments {
		return row("", "", 0, "", "", fmt.Sprintf("only the first %d attachments of this message were looked at", mail.MaxAttachments))
	}
	return nil
}

func (a *attachExport) close() error {
	defer a.spool.Discard()
	a.idx.Flush()
	if err := a.idx.Error(); err != nil {
		return err
	}
	if _, err := a.spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	w, err := a.zw.Create(attachmentIndexName)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, a.spool); err != nil {
		return err
	}
	return a.zw.Close()
}

func (a *attachExport) abort() { a.spool.Discard() }
