package syncer

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// TestScalePeopleRadarAndShelf measures the bars of the correspondents list (p95 under 500 ms at 100,000 messages), the follow-up
// radar (p95 under 300 ms) and the attachment shelf. It fills the index with 100,000 synthetic messages by SQL (no Dovecot is needed),
// which is the shape of a real mailbox: a quarter of the mail is sent by the person, conversations of four (in half of them the last message is the person's, in the others the second), about a third of the
// bodies ask something, and one message in ten carries an attachment. It only runs when FRK_SCALE is set, alone, because it is a timing.
func TestScalePeopleRadarAndShelf(t *testing.T) {
	if testing.Short() || os.Getenv("FRK_SCALE") == "" {
		t.Skip("a timing test of 100,000 messages: run it alone with FRK_SCALE=1")
	}
	const n = 100_000
	f := newFixture(t, 10)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}
	exec(`insert into mailboxes (name, special_use, sync_state) values ('INBOX', null, 'ready'), ('Sent', 'sent', 'ready')`)
	exec(`alter table contents disable trigger contents_vectors`)
	start := time.Now()
	exec(`create temp table gen as select i, (i - 1) / 4 as t, ((i - 1) % 4) + 1 as p from generate_series(1, $1::int) as i`, n)
	exec(`insert into contents (stable_key, message_id, received_at, sent_at, subject, subject_norm, from_addr, from_name, from_domain, to_addrs, cc_addrs,
  list_id, size_bytes, has_attachments, state, thread_id, body_text, snippet, attachments_read)
select 'mid:' || i, 'm' || i, timestamptz '2026-12-01 00:00:00+00' - ((($1 - i) * 30) || ' minutes')::interval, null,
  'Subject ' || t, 'subject ' || t,
  case when mine then 'me@example.test' else 'p' || (i % 2000) || '@d' || (i % 200) || '.test' end,
  case when mine then 'Me' else 'Person ' || (i % 2000) end,
  case when mine then 'example.test' else 'd' || (i % 200) || '.test' end,
  case when mine then jsonb_build_array(jsonb_build_object('name', 'Person ' || (i % 1999), 'addr', 'p' || (i % 1999) || '@d' || (i % 199) || '.test'))
       else jsonb_build_array(jsonb_build_object('name', 'Me', 'addr', 'Me@Example.test')) end,
  case when i % 7 = 0 then jsonb_build_array(jsonb_build_object('name', 'Other', 'addr', 'o' || (i % 500) || '@x.test')) else '[]'::jsonb end,
  null, 3000, i % 10 = 0, 'text', t + 1,
  'Hello there.' || E'\n' || case when i % 3 = 0 then 'Can you look at this today?' else 'Nothing to ask here.' end || E'\n' ||
    repeat('Some longer paragraph of the message body to give it weight. ', 5) || E'\n> quoted line?\n',
  'Hello there.', i % 10 <> 0
from (select g.*, ((g.t % 2 = 0 and g.p = 4) or (g.t % 2 = 1 and g.p = 2)) as mine from gen g) gg(i, t, p, mine)`, n)
	exec(`insert into message_locations (mailbox_id, uidvalidity, uid, content_id, internal_date)
select case when c.from_addr = 'me@example.test' then (select id from mailboxes where name = 'Sent') else (select id from mailboxes where name = 'INBOX') end,
  1, c.id, c.id, c.received_at from contents c`)
	exec(`insert into attachments (content_id, idx, filename, mime, size_bytes, sha256)
select c.id, 0, 'file' || (c.id % 3000) || case when c.id % 5 = 0 then '.pdf' else '.png' end,
  case when c.id % 5 = 0 then 'application/pdf' else 'image/png' end, 1000 + (c.id % 3000) * 700, sha256(('file' || (c.id % 3000))::bytea)
from contents c where c.has_attachments`)
	exec(`alter table contents enable trigger contents_vectors`)
	exec(`vacuum analyze`)
	t.Logf("LOAD %d messages in %s", n, time.Since(start).Round(time.Millisecond))

	svc := &search.Service{Users: f.users, Now: func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }}
	measure := func(name string, runs int, bar time.Duration, fn func() (int, error)) {
		t.Helper()
		var took []time.Duration
		got := 0
		for i := 0; i < runs; i++ {
			s := time.Now()
			c, err := fn()
			took = append(took, time.Since(s))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got = c
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		p95 := took[(len(took)*95)/100]
		t.Logf("%-40s %6d rows  median %7s  p95 %7s  (runs %d)", name, got, took[len(took)/2].Round(time.Millisecond), p95.Round(time.Millisecond), runs)
		if bar > 0 && p95 > bar {
			t.Errorf("%s takes p95 %s: the bar is %s", name, p95, bar)
		}
	}
	people := func(p search.CorrespondentParams) func() (int, error) {
		return func() (int, error) {
			page, err := svc.Correspondents(ctx, f.uid, p)
			return page.Total, err
		}
	}
	searchFn := func(q string) func() (int, error) {
		return func() (int, error) {
			h, err := svc.Search(ctx, f.uid, q, 50)
			return len(h), err
		}
	}
	measure("is:vip (no addresses needed)", 10, 0, func() (int, error) {
		h, err := svc.Search(ctx, f.uid, "is:vip", 1)
		return len(h), err
	})
	const bar500, bar300 = 500 * time.Millisecond, 300 * time.Millisecond
	measure("the person's own addresses (Sent folder)", 10, 0, func() (int, error) {
		a, err := svc.SelfAddresses(ctx, f.uid)
		return len(a), err
	})
	measure("correspondents by volume", 10, bar500, people(search.CorrespondentParams{}))
	measure("correspondents by recent", 10, bar500, people(search.CorrespondentParams{Sort: "recent"}))
	measure("correspondents search 'person 12'", 10, bar500, people(search.CorrespondentParams{Search: "person 12"}))
	measure("correspondents, a query (last year)", 10, bar500, people(search.CorrespondentParams{Query: "newer:1y"}))
	measure("organisations by volume", 10, bar500, func() (int, error) {
		p, err := svc.Organisations(ctx, f.uid, search.CorrespondentParams{})
		return p.Total, err
	})
	measure("person card", 10, bar500, func() (int, error) {
		_, err := svc.Correspondent(ctx, f.uid, "p12@d12.test")
		return 1, err
	})
	measure("is:awaiting-reply (50 hits)", 20, bar300, searchFn("is:awaiting-reply"))
	measure("is:unanswered-by-me (50 hits)", 20, bar300, searchFn("is:unanswered-by-me"))
	measure("awaiting:1w (50 hits)", 20, bar300, searchFn("awaiting:1w"))
	measure("is:awaiting-reply, facets (3 counts)", 10, 0, func() (int, error) {
		fc, err := svc.Facets(ctx, f.uid, "is:awaiting-reply")
		return fc.Total, err
	})
	measure("is:unanswered-by-me, facets (3 counts)", 10, 0, func() (int, error) {
		fc, err := svc.Facets(ctx, f.uid, "is:unanswered-by-me")
		return fc.Total, err
	})
	measure("is:vip (50 hits)", 20, bar300, searchFn("is:vip"))
	measure("shelf first page (page, count, 5 facets)", 10, bar500, func() (int, error) {
		p, err := svc.Shelf(ctx, f.uid, search.ShelfParams{})
		return p.Total, err
	})
	measure("shelf, ext:pdf", 10, bar500, func() (int, error) {
		p, err := svc.Shelf(ctx, f.uid, search.ShelfParams{Query: "ext:pdf"})
		return p.Total, err
	})
	measure("shelf messages of one file", 10, bar300, func() (int, error) {
		m, _, err := svc.ShelfMessages(ctx, f.uid, shaOf([]byte("file7")), 50, "")
		return len(m), err
	})
	// The sidebar counts every lens each minute: the radar's three, and the shelf's view is not a lens.
	for _, tpl := range search.Templates() {
		if _, err := svc.CreateLens(ctx, f.uid, tpl.Name, tpl.Query); err != nil {
			t.Fatal(err)
		}
	}
	measure("lenses: waiting, needs reply, VIPs (count, new, weeks)", 5, 0, func() (int, error) {
		l, err := svc.ListLenses(ctx, f.uid)
		return len(l), err
	})
}
