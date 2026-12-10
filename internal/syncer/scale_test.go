package syncer

import (
	"context"
	"os"
	"runtime"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// TestScale measures the bars of docs/spec/20 P2 on a 100,000-message mailbox: the initial sync rate, a keyword query
// with two facets (p95 under 300 ms), the timeline's answer (under 200 ms), and the same searches with rules and lenses
// in force. It needs the scale mailbox: `task seed:load`, then `task test:scale`. It is slow on purpose, and it only runs
// when FRK_SCALE is set, because its bars are timings and other tests on the machine would disturb them.
func TestScale(t *testing.T) {
	if testing.Short() || os.Getenv("FRK_SCALE") == "" {
		t.Skip("a timing test of the 100,000-message mailbox: run it alone with `task test:scale`, so that nothing else competes for the machine")
	}
	sy, f, pool := realFixture(t, "load")
	ctx := context.Background()
	var onServer int
	for _, c := range unseenOnServer(t, pool, f.uid) {
		onServer += int(c[0])
	}
	if onServer < 90000 {
		t.Skipf("the load mailbox holds %d messages: run `task seed:load` first", onServer)
	}

	refs, err := sy.Discover(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	added := 0
	for _, r := range refs {
		res, err := sy.SyncMailbox(ctx, f.uid, r.Name)
		if err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
		added += res.Added
	}
	took := time.Since(start)
	t.Logf("SYNC %d messages in %d folders in %s: %.0f messages/s with their text read (the bar is 300/s for the metadata pass alone)",
		added, len(refs), took.Round(time.Millisecond), float64(added)/took.Seconds())
	if added != onServer {
		t.Errorf("indexed %d of the %d messages on the server", added, onServer)
	}
	// A database that was just filled has no statistics and no visibility map. Autovacuum does both within minutes of a load
	// this size, so VACUUM ANALYZE stands in for it: the numbers are then the ones people get.
	if _, err := f.pool.Exec(ctx, "vacuum analyze"); err != nil {
		t.Fatal(err)
	}

	svc := &search.Service{Users: f.users, Now: func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }}
	const keywordTwoFacets = "budget in:INBOX has:attachment"
	p95 := func(name string, q string, runs int) time.Duration {
		var took []time.Duration
		hits := 0
		for i := 0; i < runs; i++ {
			s := time.Now()
			h, err := svc.Search(ctx, f.uid, q, 50)
			took = append(took, time.Since(s))
			if err != nil {
				t.Fatalf("%s %q: %v", name, q, err)
			}
			hits = len(h)
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		p := took[(len(took)*95)/100]
		t.Logf("SEARCH %-28s %5d hits, p95 %s over %d runs", name+":", hits, p.Round(time.Millisecond), runs)
		return p
	}

	bar := p95("keyword and two facets", keywordTwoFacets, 20)
	if bar > 300*time.Millisecond {
		t.Errorf("a keyword query with two facets takes p95 %s: the bar is 300 ms at 100,000 messages", bar)
	}
	p95("keyword, phrase", `"quarterly report" OR invoice`, 20)
	p95("from: and a date", "from:alice after:2024-01-01", 20)
	p95("body: (unindexed)", "body:invoice", 5)

	// Results grouped by conversation or sender rank every matching message first, so they cost more than the plain kind.
	grouped := func(name, q string, g search.Group) {
		var took []time.Duration
		rows := 0
		for i := 0; i < 10; i++ {
			s := time.Now()
			h, err := svc.SearchBy(ctx, f.uid, q, 50, g)
			took = append(took, time.Since(s))
			if err != nil {
				t.Fatalf("%s %q: %v", name, q, err)
			}
			rows = len(h)
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		t.Logf("SEARCH %-28s %5d rows, p95 %s over 10 runs", name+":", rows, took[(len(took)*95)/100].Round(time.Millisecond))
	}
	grouped("keyword by conversation", "budget", search.GroupThread)
	grouped("keyword by sender", "budget", search.GroupSender)
	grouped("everything by conversation", "in:any", search.GroupThread)

	// The timeline and the facets are what the scrubber and the rail wait for. The first answer is cold, so it is reported on
	// its own; the bar is judged on the p95 of ten.
	var months int
	var cold time.Duration
	var runs []time.Duration
	for i := 0; i < 10; i++ {
		s := time.Now()
		buckets, err := svc.Histogram(ctx, f.uid, "")
		d := time.Since(s)
		if err != nil {
			t.Fatal(err)
		}
		months = len(buckets)
		if i == 0 {
			cold = d
		}
		runs = append(runs, d)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i] < runs[j] })
	histo := runs[(len(runs)*95)/100]
	t.Logf("TIMELINE %d months, everything: cold %s, median %s, p95 %s (the bar is 200 ms for a jump)", months,
		cold.Round(time.Millisecond), runs[len(runs)/2].Round(time.Millisecond), histo.Round(time.Millisecond))
	if histo > 200*time.Millisecond {
		t.Errorf("the timeline takes p95 %s: the bar is 200 ms", histo)
	}
	// What the database does for it, so that a slow answer can be traced.
	rows, err := f.pool.Query(ctx, `explain (analyze, buffers, timing off)
select to_char(date_trunc('month', c.received_at at time zone 'UTC'), 'YYYY-MM'), count(*) from contents c
where not ((exists (select 1 from suppressions sg where sg.content_id = c.id and sg.kind = 'ignored')) and not exists (select 1 from suppressions sx where sx.content_id = c.id and sx.kind = 'rehabilitated'))
and exists (select 1 from message_locations lv join mailboxes mv on mv.id = lv.mailbox_id where lv.content_id = c.id and lv.expunged_at is null and not mv.excluded)
group by 1 order by 1`)
	if err == nil {
		for rows.Next() {
			var line string
			_ = rows.Scan(&line)
			t.Logf("PLAN %s", line)
		}
		rows.Close()
	}
	s := time.Now()
	if _, err := svc.Facets(ctx, f.uid, keywordTwoFacets); err != nil {
		t.Fatal(err)
	}
	t.Logf("FACETS for %q: %s", keywordTwoFacets, time.Since(s).Round(time.Millisecond))

	// The same with the features that now run on every query: one rule, and a lens.
	if _, err := svc.CreateRule(ctx, f.uid, "Large attachments", "size:>5MB"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateLens(ctx, f.uid, "This month", "newer:30d"); err != nil {
		t.Fatal(err)
	}
	withRules := p95("with a rule and a lens", keywordTwoFacets, 20)
	if withRules > 300*time.Millisecond {
		t.Errorf("with a rule and a lens the query takes p95 %s: the bar is 300 ms", withRules)
	}
	s = time.Now()
	lenses, err := svc.ListLenses(ctx, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("LENSES %d lenses counted in %s (read every minute by the sidebar)", len(lenses), time.Since(s).Round(time.Millisecond))

	// Tagging a big selection is staged, applied and undone through a query (docs/spec/20, P3: 20,000 messages in under 10 s,
	// and undo restores the exact previous state).
	if _, err := svc.CreateTag(ctx, f.uid, "Scale", ""); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		var snap string
		if err := f.pool.QueryRow(ctx, "select count(*) || ':' || coalesce(md5(string_agg(content_id::text, ',' order by content_id)), '') from content_tags").Scan(&snap); err != nil {
			t.Fatal(err)
		}
		return snap
	}
	before := snapshot()
	const bulkQuery = "has:attachment"
	staged, err := svc.StageBulk(ctx, f.uid, search.Selection{Query: bulkQuery}, search.BulkAction{Kind: search.TagAdd, Tag: "Scale"})
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	applied, err := svc.ApplyBulk(ctx, f.uid, staged.ID)
	if err != nil {
		t.Fatal(err)
	}
	tagTook := time.Since(start)
	t.Logf("TAG %q matched %d, tagged %d in %s ; the bar is 20,000 in 10 s", bulkQuery, applied.Matched, applied.Changed, tagTook.Round(time.Millisecond))
	if applied.Changed >= 20_000 && tagTook > 10*time.Second {
		t.Errorf("tagging %d messages took %s: the bar is 10 s for 20,000", applied.Changed, tagTook)
	}
	start = time.Now()
	if _, err := svc.UndoBulk(ctx, f.uid, staged.ID); err != nil {
		t.Fatal(err)
	}
	t.Logf("UNDO of %d took %s", applied.Changed, time.Since(start).Round(time.Millisecond))
	if after := snapshot(); after != before {
		t.Errorf("undo must restore the exact previous state: %s before, %s after", before, after)
	}

	// An MBOX of every message streams with constant memory (docs/spec/20, P3: 50,000 messages, under 100 MB of growth).
	exp := &Exports{Sy: f.sy, Dir: t.TempDir(), Max: 100_000}
	exp.Enqueue = func(ctx context.Context, userID, id int64) error { return exp.Run(ctx, userID, id) }
	if err := exp.Open(); err != nil {
		t.Fatal(err)
	}
	defer exp.Close()
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			for cur := peak.Load(); m.HeapAlloc > cur && !peak.CompareAndSwap(cur, m.HeapAlloc); cur = peak.Load() {
			}
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	start = time.Now()
	x, err := exp.Create(ctx, f.uid, search.Selection{Query: "after:2000-01-01"}, "mbox")
	close(stop)
	<-sampled
	if err != nil {
		t.Fatal(err)
	}
	growth := (float64(peak.Load()) - float64(base.HeapAlloc)) / (1 << 20)
	t.Logf("EXPORT mbox of %d messages (%d MB) in %s; the heap grew by at most %.0f MB; the bar is under 100 MB", x.Done, x.Size>>20, time.Since(start).Round(time.Millisecond), growth)
	if x.State != "done" || x.Done < 50_000 {
		t.Errorf("the export: %+v", x)
	}
	if growth > 100 {
		t.Errorf("the heap grew by %.0f MB while writing the export: it must stream", growth)
	}
}
