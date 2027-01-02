package syncer

import (
	"context"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// TestScaleFileBrowser measures the bars of the file browser (docs/spec/15 §12, slice 1): a directory listing (children with counts) at
// p95 under 300 ms and a page of files under 400 ms, at 100,000 messages and about 50,000 attachments. It fills the index by SQL (no Dovecot
// is needed): 200 tags three levels deep on most messages, 20 folders nested two deep, 200 sender domains of 10 people, files by about
// 30,000 distinct hashes, and a keyword in one body of ten. It only runs when FRK_SCALE is set, alone, because it is a timing.
func TestScaleFileBrowser(t *testing.T) {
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
	start := time.Now()
	exec(`insert into mailboxes (name, delimiter, special_use, sync_state)
select case when g = 0 then 'INBOX' when g = 1 then 'Sent' when g < 11 then 'Archive/' || (2015 + g) else 'Projects/P' || g end, '/',
  case when g = 1 then 'sent' end, 'ready' from generate_series(0, 19) g`)
	exec(`alter table contents disable trigger contents_vectors`)
	exec(`create temp table gen as select i from generate_series(1, $1::int) as i`, n)
	exec(`insert into contents (stable_key, message_id, received_at, subject, subject_norm, from_addr, from_name, from_domain, to_addrs, cc_addrs,
  size_bytes, has_attachments, state, thread_id, body_text, snippet, attachments_read)
select 'mid:' || i, 'm' || i, timestamptz '2026-12-01 00:00:00+00' - (((100000 - i) * 37) || ' minutes')::interval, 'Subject ' || (i / 4), 'subject ' || (i / 4),
  'p' || (i % 2000) || '@d' || (i % 200) || '.test', 'Person ' || (i % 2000), 'd' || (i % 200) || '.test',
  '[]'::jsonb, '[]'::jsonb, 3000, i % 3 = 0, 'text', i / 4 + 1,
  case when i % 10 = 0 then 'The invoice is attached, please pay.' else 'Hello there, nothing to see.' end || repeat(' Some longer paragraph of the message body to give it weight.', 4),
  'Hello there.', i % 3 <> 0
from gen`)
	exec(`update contents set tsv = to_tsvector('english', body_text), tsv_nl = to_tsvector('dutch', body_text), tsv_fr = to_tsvector('french', body_text),
  tsv_exact = to_tsvector('simple', unaccent(body_text))`)
	exec(`insert into message_locations (mailbox_id, uidvalidity, uid, content_id, internal_date)
select (select id from mailboxes order by id offset (c.id % 20) limit 1), 1, c.id, c.id, c.received_at from contents c`)
	// One message in three has one or two attachments: about 50,000 in all, from about 30,000 distinct files.
	exec(`insert into attachments (content_id, idx, filename, mime, size_bytes, sha256)
select c.id, k, 'file' || ((c.id / 3 * 7 + k) % 30000) || case when (c.id + k) % 5 = 0 then '.pdf' when (c.id + k) % 5 = 1 then '.xlsx' when (c.id + k) % 5 = 2 then '.docx' else '.png' end,
  case when (c.id + k) % 5 = 0 then 'application/pdf' when (c.id + k) % 5 = 3 or (c.id + k) % 5 = 4 then 'image/png' else 'application/octet-stream' end,
  1000 + (c.id % 3000) * 700, sha256((((c.id / 3 * 7 + k) % 30000))::text::bytea)
from contents c cross join lateral generate_series(0, ((c.id / 3) % 2)::int) k where c.has_attachments`)
	// 200 tags, Area a / Client b / Topic c; a message has one or two of them, and three in ten have none.
	exec(`insert into tags (name) select 'Area' || a || '/Client' || b || '/Topic' || c from generate_series(0, 4) a, generate_series(0, 7) b, generate_series(0, 4) c`)
	exec(`insert into tags (name) select 'Area' || a || '/Client' || b from generate_series(0, 4) a, generate_series(0, 7) b`)
	exec(`insert into content_tags (content_id, tag_id, stable_key)
select c.id, t.id, c.stable_key from contents c join lateral (select id from tags order by id offset (c.id % 240) limit 1) t on true where c.id % 10 >= 3`)
	exec(`insert into content_tags (content_id, tag_id, stable_key)
select c.id, t.id, c.stable_key from contents c join lateral (select id from tags order by id offset ((c.id * 13) % 240) limit 1) t on true where c.id % 10 >= 7
on conflict do nothing`)
	exec(`alter table contents enable trigger contents_vectors`)
	exec(`vacuum analyze`)
	var atts, files int
	_ = f.pool.QueryRow(ctx, `select count(*), count(distinct sha256) from attachments`).Scan(&atts, &files)
	t.Logf("LOAD %d messages, %d attachments, %d distinct files in %s", n, atts, files, time.Since(start).Round(time.Millisecond))

	defer func() { // keep the database for a look at the plans: FRK_SCALE_HOLD=300 waits five minutes at the end
		if hold := os.Getenv("FRK_SCALE_HOLD"); hold != "" {
			var name string
			_ = f.pool.QueryRow(ctx, `select current_database()`).Scan(&name)
			secs, _ := strconv.Atoi(hold)
			t.Logf("HOLD database %s for %d s", name, secs)
			time.Sleep(time.Duration(secs) * time.Second)
		}
	}()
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
		t.Logf("%-58s %6d rows  median %7s  p95 %7s  (runs %d)", name, got, took[len(took)/2].Round(time.Millisecond), p95.Round(time.Millisecond), runs)
		if bar > 0 && p95 > bar {
			t.Errorf("%s takes p95 %s: the bar is %s", name, p95, bar)
		}
	}
	const dirBar, filesBar = 300 * time.Millisecond, 400 * time.Millisecond
	dirs := func(root string, path []string, q string) func() (int, error) {
		return func() (int, error) {
			d, err := svc.Dirs(ctx, f.uid, root, path, q)
			return len(d), err
		}
	}
	page := func(root string, path []string, p search.FilesParams) func() (int, error) {
		return func() (int, error) {
			p.Limit = 100
			r, err := svc.Files(ctx, f.uid, root, path, p)
			return len(r.Items), err
		}
	}
	const kw = "invoice ext:pdf newer:2y" // a keyword and two file filters
	for _, q := range []string{"", kw} {
		suffix := ""
		if q != "" {
			suffix = " [" + q + "]"
		}
		measure("dirs label root"+suffix, 10, dirBar, dirs(search.RootLabel, nil, q))
		measure("dirs label Area0"+suffix, 10, dirBar, dirs(search.RootLabel, []string{"Area0"}, q))
		measure("dirs label Area0/Client0"+suffix, 10, dirBar, dirs(search.RootLabel, []string{"Area0", "Client0"}, q))
		measure("dirs person root"+suffix, 10, dirBar, dirs(search.RootPerson, nil, q))
		measure("dirs person d7.test"+suffix, 10, dirBar, dirs(search.RootPerson, []string{"d7.test"}, q))
		measure("dirs folder root"+suffix, 10, dirBar, dirs(search.RootFolder, nil, q))
		measure("dirs folder Archive"+suffix, 10, dirBar, dirs(search.RootFolder, []string{"Archive"}, q))
		measure("dirs date root"+suffix, 10, dirBar, dirs(search.RootDate, nil, q))
		measure("dirs date 2026"+suffix, 10, dirBar, dirs(search.RootDate, []string{"2026"}, q))
		measure("dirs type root"+suffix, 10, dirBar, dirs(search.RootType, nil, q))
		measure("dirs type image"+suffix, 10, dirBar, dirs(search.RootType, []string{"image"}, q))
		measure("files label Area0 recursive"+suffix, 10, filesBar, page(search.RootLabel, []string{"Area0"}, search.FilesParams{Query: q, Recursive: true}))
		measure("files label Area0/Client0/Topic0"+suffix, 10, filesBar, page(search.RootLabel, []string{"Area0", "Client0", "Topic0"}, search.FilesParams{Query: q}))
		measure("files label (no label)"+suffix, 10, filesBar, page(search.RootLabel, []string{search.NoLabelDir}, search.FilesParams{Query: q}))
		measure("files label root, everything"+suffix, 10, filesBar, page(search.RootLabel, nil, search.FilesParams{Query: q, Recursive: true}))
		measure("files person address"+suffix, 10, filesBar, page(search.RootPerson, []string{"d7.test", "p7@d7.test"}, search.FilesParams{Query: q}))
		measure("files folder Archive recursive"+suffix, 10, filesBar, page(search.RootFolder, []string{"Archive"}, search.FilesParams{Query: q, Recursive: true}))
		measure("files folder INBOX"+suffix, 10, filesBar, page(search.RootFolder, []string{"INBOX"}, search.FilesParams{Query: q}))
		measure("files date 2026-11"+suffix, 10, filesBar, page(search.RootDate, []string{"2026", "11"}, search.FilesParams{Query: q}))
		measure("files type image/png"+suffix, 10, filesBar, page(search.RootType, []string{"image", "png"}, search.FilesParams{Query: q}))
		measure("files type pdf recursive, by copies"+suffix, 10, filesBar, page(search.RootType, []string{"pdf"}, search.FilesParams{Query: q, Recursive: true, Sort: "copies"}))
	}
}
