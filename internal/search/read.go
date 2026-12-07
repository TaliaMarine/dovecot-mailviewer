package search

import (
	"context"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
)

// Read state (docs/spec/03 §3, G-03a): what the person has read in the app. Changing it never touches the mail server.

// MessageRef is one copy of a message, as its id names it.
type MessageRef struct {
	Mailbox  string
	Validity uint32
	UID      uint32
}

// SetRead marks a message read or unread, in the app only.
func (s *Service) SetRead(ctx context.Context, userID int64, m MessageRef, read bool) error {
	id, q, err := s.contentOf(ctx, userID, m.Mailbox, m.Validity, m.UID)
	if err != nil {
		return err
	}
	if read {
		if err := q.MarkRead(ctx, id); err != nil {
			return err
		}
		return nil
	}
	return q.MarkUnread(ctx, id)
}

// ReadIDs returns which of the given messages (by their ids, as the list gives them) are read in the app. It is one
// query however many there are, so a page of the folder list costs what one message does.
func (s *Service) ReadIDs(ctx context.Context, userID int64, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(ids))
	validities := make([]int64, 0, len(ids))
	uids := make([]int64, 0, len(ids))
	back := map[string]string{}
	for _, id := range ids {
		box, validity, uid, err := mailbox.DecodeID(id)
		if err != nil {
			continue // not an id this server made: it cannot be read, so it is not read
		}
		names = append(names, box)
		validities = append(validities, int64(validity))
		uids = append(uids, int64(uid))
		back[copyKey(box, validity, uid)] = id
	}
	rows, err := pool.Query(ctx, `
select m.name, l.uidvalidity, l.uid
from unnest($1::text[], $2::bigint[], $3::bigint[]) as want(name, validity, uid)
join mailboxes m on m.name = want.name
join message_locations l on l.mailbox_id = m.id and l.uidvalidity = want.validity and l.uid = want.uid and l.expunged_at is null
join read_state rs on rs.content_id = l.content_id`, names, validities, uids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		var validity, uid int64
		if err := rows.Scan(&name, &validity, &uid); err != nil {
			return nil, err
		}
		if id, ok := back[copyKey(name, uint32(validity), uint32(uid))]; ok {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func copyKey(name string, validity, uid uint32) string {
	return mailbox.EncodeID(name, validity, uid)
}
