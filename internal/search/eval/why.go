package eval

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Why prints how one message is indexed, so that a miss of the quality gate can be explained: what state it is in, what it
// carries, how much text was read from it and from its attachments (and why not, when not), and, for each word given, whether
// the word is in each of the message's vectors. It reads, and prints no more of the text than its length.
func Why(ctx context.Context, w io.Writer, pool *pgxpool.Pool, key, words string) error {
	key = strings.ToLower(strings.TrimSpace(key))
	var id int64
	var state, subject string
	var textNote *string
	var bodyLen, attLen int
	var hasAtt, attRead bool
	err := pool.QueryRow(ctx, `select id, state, subject, text_note, coalesce(length(body_text), 0), coalesce(length(attachment_text), 0),
  has_attachments, attachments_read from contents where stable_key = $1`, key).
		Scan(&id, &state, &subject, &textNote, &bodyLen, &attLen, &hasAtt, &attRead)
	if err != nil {
		return fmt.Errorf("no message with the key %q in the index: %w", key, err)
	}
	fmt.Fprintf(w, "message %d: %q\n", id, subject)
	fmt.Fprintf(w, "  state %s, text note %s\n", state, deref(textNote))
	fmt.Fprintf(w, "  body text %d characters, attachment text %d characters, has attachments %v, attachments read %v\n", bodyLen, attLen, hasAtt, attRead)
	rows, err := pool.Query(ctx, `select idx, filename, mime, size_bytes, text_note from attachments where content_id = $1 order by idx`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var idx int
		var name, mime string
		var size int64
		var note *string
		if err := rows.Scan(&idx, &name, &mime, &size, &note); err != nil {
			return err
		}
		fmt.Fprintf(w, "  attachment %d: %q %s %d bytes, note: %s\n", idx, name, mime, size, deref(note))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, word := range strings.Fields(words) {
		var en, nl, fr, ex bool
		err := pool.QueryRow(ctx, `select tsv @@ websearch_to_tsquery('english', frk_fold($2)), tsv_nl @@ websearch_to_tsquery('dutch', frk_fold($2)),
  tsv_fr @@ websearch_to_tsquery('french', frk_fold($2)), tsv_exact @@ websearch_to_tsquery('simple', unaccent(frk_fold($2)))
from contents where id = $1`, id, word).Scan(&en, &nl, &fr, &ex)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "  word %q: english %v, dutch %v, french %v, exact %v\n", word, en, nl, fr, ex)
	}
	return nil
}

func deref(s *string) string {
	if s == nil || *s == "" {
		return "(none)"
	}
	return *s
}
