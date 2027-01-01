package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/imap"
)

// content is one message as the index keeps it (one row of contents), in the shape the bulk insert reads.
type content struct {
	StableKey     string          `json:"stable_key"`
	MessageID     *string         `json:"message_id"`
	InReplyTo     []string        `json:"in_reply_to"`
	References    []string        `json:"references_ids"`
	SentAt        *time.Time      `json:"sent_at"`
	ReceivedAt    time.Time       `json:"received_at"`
	Subject       string          `json:"subject"`
	SubjectNorm   string          `json:"subject_norm"`
	FromAddr      *string         `json:"from_addr"`
	FromName      *string         `json:"from_name"`
	FromDomain    *string         `json:"from_domain"`
	To            json.RawMessage `json:"to_addrs"`
	Cc            json.RawMessage `json:"cc_addrs"`
	ReplyTo       json.RawMessage `json:"reply_to"`
	ListID        *string         `json:"list_id"`
	Size          int64           `json:"size_bytes"`
	HasAttachment bool            `json:"has_attachments"`
	HdrSignals    []string        `json:"hdr_signals"` // nil (null) when the headers were not read: a job reads them later
}

// location is one copy of a message in a folder.
type location struct {
	UID          uint32    `json:"uid"`
	StableKey    string    `json:"stable_key"`
	Flags        []string  `json:"flags"`
	Keywords     []string  `json:"keywords"`
	ModSeq       *int64    `json:"modseq"`
	InternalDate time.Time `json:"internal_date"`
}

// store writes one batch: the messages it holds, then where they are, in one transaction.
func store(ctx context.Context, pool *pgxpool.Pool, mailboxID, validity int64, metas []imap.Meta) error {
	if len(metas) == 0 {
		return nil
	}
	contents, locations := convert(metas)
	cj, err := json.Marshal(contents)
	if err != nil {
		return err
	}
	lj, err := json.Marshal(locations)
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after commit this does nothing
	// A message that is already known keeps its row (the earliest arrival wins). One that was a tombstone comes back,
	// with fresh metadata: it has a copy on the server again.
	if _, err := tx.Exec(ctx, upsertContents, cj); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, upsertLocations, mailboxID, validity, lj); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const upsertContents = `
insert into contents (stable_key, message_id, in_reply_to, references_ids, sent_at, received_at, subject, subject_norm,
  from_addr, from_name, from_domain, to_addrs, cc_addrs, reply_to, list_id, size_bytes, has_attachments, hdr_signals)
select x.stable_key, x.message_id, coalesce(x.in_reply_to, '{}'), coalesce(x.references_ids, '{}'), x.sent_at, x.received_at,
  x.subject, x.subject_norm, x.from_addr, x.from_name, x.from_domain, x.to_addrs, x.cc_addrs, x.reply_to, x.list_id,
  x.size_bytes, x.has_attachments, x.hdr_signals
from jsonb_to_recordset($1::jsonb) as x(stable_key text, message_id text, in_reply_to text[], references_ids text[],
  sent_at timestamptz, received_at timestamptz, subject text, subject_norm text, from_addr text, from_name text,
  from_domain text, to_addrs jsonb, cc_addrs jsonb, reply_to jsonb, list_id text, size_bytes bigint, has_attachments boolean, hdr_signals text[])
on conflict (stable_key) do update set
  received_at = least(contents.received_at, excluded.received_at),
  state = case when contents.state = 'removed' then 'metadata' else contents.state end,
  removed_at = null,
  message_id = case when contents.state = 'removed' then excluded.message_id else contents.message_id end,
  in_reply_to = case when contents.state = 'removed' then excluded.in_reply_to else contents.in_reply_to end,
  references_ids = case when contents.state = 'removed' then excluded.references_ids else contents.references_ids end,
  sent_at = case when contents.state = 'removed' then excluded.sent_at else contents.sent_at end,
  subject = case when contents.state = 'removed' then excluded.subject else contents.subject end,
  subject_norm = case when contents.state = 'removed' then excluded.subject_norm else contents.subject_norm end,
  from_addr = case when contents.state = 'removed' then excluded.from_addr else contents.from_addr end,
  from_name = case when contents.state = 'removed' then excluded.from_name else contents.from_name end,
  from_domain = case when contents.state = 'removed' then excluded.from_domain else contents.from_domain end,
  to_addrs = case when contents.state = 'removed' then excluded.to_addrs else contents.to_addrs end,
  cc_addrs = case when contents.state = 'removed' then excluded.cc_addrs else contents.cc_addrs end,
  reply_to = case when contents.state = 'removed' then excluded.reply_to else contents.reply_to end,
  list_id = case when contents.state = 'removed' then excluded.list_id else contents.list_id end,
  size_bytes = case when contents.state = 'removed' then excluded.size_bytes else contents.size_bytes end,
  has_attachments = case when contents.state = 'removed' then excluded.has_attachments else contents.has_attachments end,
  hdr_signals = case when contents.state = 'removed' or contents.hdr_signals is null or contents.hdr_signals = '{unknown}' then excluded.hdr_signals else contents.hdr_signals end`

const upsertLocations = `
insert into message_locations (mailbox_id, uidvalidity, uid, content_id, flags, keywords, modseq, internal_date)
select $1, $2, x.uid, c.id, coalesce(x.flags, '{}'), coalesce(x.keywords, '{}'), x.modseq, x.internal_date
from jsonb_to_recordset($3::jsonb) as x(uid bigint, stable_key text, flags text[], keywords text[], modseq bigint, internal_date timestamptz)
join contents c on c.stable_key = x.stable_key
on conflict (mailbox_id, uidvalidity, uid) do update set
  content_id = excluded.content_id, flags = excluded.flags, keywords = excluded.keywords, modseq = excluded.modseq,
  internal_date = excluded.internal_date, expunged_at = null`

// convert turns fetched metadata into rows. Two messages of one batch with the same stable key (a duplicate in one
// folder) share a content row, since the bulk insert cannot touch a row twice.
func convert(metas []imap.Meta) ([]content, []location) {
	var contents []content
	var locations []location
	index := map[string]int{}
	for _, m := range metas {
		key := stableKey(m)
		c := toContent(m, key)
		if i, ok := index[key]; ok {
			if c.ReceivedAt.Before(contents[i].ReceivedAt) {
				contents[i].ReceivedAt = c.ReceivedAt
			}
		} else {
			index[key] = len(contents)
			contents = append(contents, c)
		}
		flags, keywords := sortedFlags(m.Flags)
		l := location{UID: m.UID, StableKey: key, Flags: flags, Keywords: keywords, InternalDate: m.Arrived}
		if m.ModSeq > 0 {
			ms := int64(m.ModSeq)
			l.ModSeq = &ms
		}
		locations = append(locations, l)
	}
	return contents, locations
}

func toContent(m imap.Meta, key string) content {
	c := content{
		StableKey: key, InReplyTo: nonNil(m.InReplyTo), References: nonNil(m.References), ReceivedAt: m.Arrived,
		Subject: m.Subject, SubjectNorm: normalizeSubject(m.Subject), To: addrJSON(m.To), Cc: addrJSON(m.Cc), ReplyTo: addrJSON(m.ReplyTo),
		Size: m.Size, HasAttachment: m.HasAttachments, HdrSignals: m.HdrSignals,
	}
	if m.MessageID != "" {
		id := m.MessageID
		c.MessageID = &id
	}
	if !m.Date.IsZero() && m.Date.Year() >= 1970 && m.Date.Before(time.Now().AddDate(1, 0, 0)) {
		d := m.Date.UTC()
		c.SentAt = &d
	}
	if c.ReceivedAt.IsZero() {
		c.ReceivedAt = time.Unix(0, 0).UTC() // INTERNALDATE is required by IMAP; a broken server must not break the index
	}
	if len(m.From) > 0 {
		addr := strings.ToLower(m.From[0].Addr)
		c.FromAddr = &addr
		if m.From[0].Name != "" {
			n := m.From[0].Name
			c.FromName = &n
		}
		if _, dom, ok := strings.Cut(addr, "@"); ok && dom != "" {
			c.FromDomain = &dom
		}
	}
	if m.ListID != "" {
		l := m.ListID
		c.ListID = &l
	}
	return c
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func addrJSON(in []imap.Address) json.RawMessage {
	type a struct {
		Name string `json:"name,omitempty"`
		Addr string `json:"addr"`
	}
	out := make([]a, 0, len(in))
	for _, x := range in {
		out = append(out, a{Name: x.Name, Addr: strings.ToLower(x.Addr)})
	}
	b, _ := json.Marshal(out)
	return b
}

// stableKey identifies a message across folders, moves and copies (03 §3): its Message-ID when it has one, and a hash
// of what identifies it otherwise.
func stableKey(m imap.Meta) string {
	if id := strings.ToLower(strings.TrimSpace(m.MessageID)); id != "" && len(id) <= 500 {
		return "mid:" + id
	}
	var from string
	if len(m.From) > 0 {
		from = strings.ToLower(m.From[0].Addr)
	}
	h := sha256.Sum256([]byte(strings.Join([]string{m.Date.UTC().Format(time.RFC3339), from, m.Subject, itoa(m.Size)}, "\x00")))
	return "h:" + hex.EncodeToString(h[:16])
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

var (
	replyPrefix = regexp.MustCompile(`(?i)^\s*(re|fw|fwd|aw|wg|sv|vs|antw|tr|r)(\[\d+\])?\s*:\s*`)
	listTag     = regexp.MustCompile(`^\s*\[[^\]]{1,40}\]\s*(.+)$`)
	spaces      = regexp.MustCompile(`\s+`)
)

// normalizeSubject strips what replies and lists add to a subject, for threading (03 §3): "Re: [dev] Plans" and
// "Plans" are the same conversation.
func normalizeSubject(s string) string {
	for range 8 {
		before := s
		s = replyPrefix.ReplaceAllString(s, "")
		if m := listTag.FindStringSubmatch(s); m != nil {
			s = m[1]
		}
		if s == before {
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(spaces.ReplaceAllString(s, " ")))
}

// updateFlags writes changed flags, returning how many copies actually changed.
func updateFlags(ctx context.Context, pool *pgxpool.Pool, mailboxID, validity int64, in []imap.FlagState) (int, error) {
	changed := 0
	for i := 0; i < len(in); i += 2000 {
		chunk := in[i:min(i+2000, len(in))]
		rows := make([]map[string]any, 0, len(chunk))
		for _, f := range chunk {
			flags, keywords := sortedFlags(f.Flags)
			r := map[string]any{"uid": f.UID, "flags": flags, "keywords": keywords}
			if f.ModSeq > 0 {
				r["modseq"] = int64(f.ModSeq)
			}
			rows = append(rows, r)
		}
		j, err := json.Marshal(rows)
		if err != nil {
			return changed, err
		}
		tag, err := pool.Exec(ctx, `
update message_locations l set flags = x.flags, keywords = x.keywords, modseq = coalesce(x.modseq, l.modseq)
from jsonb_to_recordset($3::jsonb) as x(uid bigint, flags text[], keywords text[], modseq bigint)
where l.mailbox_id = $1 and l.uidvalidity = $2 and l.uid = x.uid and l.expunged_at is null
  and (l.flags is distinct from x.flags or l.keywords is distinct from x.keywords)`, mailboxID, validity, j)
		if err != nil {
			return changed, err
		}
		changed += int(tag.RowsAffected())
	}
	return changed, nil
}
