package search

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Notes (docs/spec/06 §1): a private note on a message. It lives in the person's database, is found with note: and has:note, and is
// never written to IMAP.

// Errors.
var (
	// ErrNoteText means a note needs some text, and at most MaxNote characters.
	ErrNoteText = errors.New("search: a note needs some text, up to 20,000 characters")
	// ErrNoteNotFound means the message has no note.
	ErrNoteNotFound = errors.New("search: the message has no note")
	// ErrNotIndexed means the message is not in the index yet, so nothing can be attached to it.
	ErrNotIndexed = errors.New("search: the message is not in the index yet")
)

// MaxNote is how long a note may be, in characters.
const MaxNote = 20_000

// NoteInfo is a note.
type NoteInfo struct {
	Text      string
	UpdatedAt time.Time
}

// ContentIDOf finds the message in the index that has a copy at this place on the mail server.
func (s *Service) ContentIDOf(ctx context.Context, userID int64, mailbox string, uidvalidity, uid uint32) (int64, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return 0, err
	}
	var id int64
	err = pool.QueryRow(ctx, `select l.content_id from message_locations l join mailboxes m on m.id = l.mailbox_id
where m.name = $1 and l.uidvalidity = $2 and l.uid = $3 and l.expunged_at is null`, mailbox, int64(uidvalidity), int64(uid)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotIndexed
	}
	return id, err
}

// GetNote returns the note of a message.
func (s *Service) GetNote(ctx context.Context, userID, contentID int64) (NoteInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return NoteInfo{}, err
	}
	var n NoteInfo
	err = pool.QueryRow(ctx, `select body, updated_at from notes where content_id = $1`, contentID).Scan(&n.Text, &n.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteInfo{}, ErrNoteNotFound
	}
	return n, err
}

// SetNote makes or replaces the note of a message.
func (s *Service) SetNote(ctx context.Context, userID, contentID int64, text string) (NoteInfo, error) {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > MaxNote {
		return NoteInfo{}, ErrNoteText
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return NoteInfo{}, err
	}
	var n NoteInfo
	err = pool.QueryRow(ctx, `insert into notes (content_id, stable_key, body) select c.id, c.stable_key, $2 from contents c where c.id = $1
on conflict (content_id) do update set body = excluded.body, updated_at = now() returning body, updated_at`, contentID, text).Scan(&n.Text, &n.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteInfo{}, ErrNotIndexed
	}
	return n, err
}

// DeleteNote removes the note of a message.
func (s *Service) DeleteNote(ctx context.Context, userID, contentID int64) error {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `delete from notes where content_id = $1`, contentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoteNotFound
	}
	return nil
}
