package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/bundles"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Bundles (docs/spec/06 §2): every message is sorted by intent by the scorer in package bundles, from what the index holds of it.
// The result is kept in content_bundles; `bundle:name` finds a bundle; a correction for a sender ("This is Human") wins over the
// scorer for all that sender's mail.
//
// Every read of a bundle goes through the planner's visibility condition (06 §8): mail that is ignored is not scored, not
// counted, and its bundle is not returned. The scorer reads the mail it is given from ids that the planner selected.

// Errors.
var (
	// ErrBundleName means a name that is no bundle.
	ErrBundleName = errors.New("search: there is no such bundle")
	// ErrBundleSender means something that is not one email address.
	ErrBundleSender = errors.New("search: a correction is for one email address")
	// ErrBundleOverrideNotFound means the sender has no correction to clear.
	ErrBundleOverrideNotFound = errors.New("search: there is no correction for this sender")
	// ErrNotScored means the message has no bundle (yet), or is hidden.
	ErrNotScored = errors.New("search: the message has no bundle yet")
)

// bundleBatch is how many messages the scoring job reads, scores and writes at a time.
const bundleBatch = 2000

// senderRE is a single address: no spaces, quotes, brackets, commas or colons, so it can be written into a query safely.
var senderRE = regexp.MustCompile(`^[^\s@"'<>()\[\],;:\\]+@[^\s@"'<>()\[\],;:\\]+\.[^\s@"'<>()\[\],;:\\]+$`)

// CleanSender normalises an address for a correction.
func CleanSender(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > 254 || !senderRE.MatchString(s) {
		return "", ErrBundleSender
	}
	return s, nil
}

// bundle is the compiler for bundle:name. Names are the bundles' lower-case names; the singular forms of docs/spec/05 §1 work too.
func (c *compiler) bundle(n *query.Field) (string, error) {
	b, ok := bundles.Parse(n.Value)
	if !ok {
		return "", &query.Error{At: n.At, Msg: "bundle: write one of " + bundles.Names()}
	}
	return fmt.Sprintf("exists (select 1 from content_bundles cb where cb.content_id = c.id and cb.bundle = %s)", c.arg(string(b))), nil
}

// BundleCount is how many visible messages a bundle holds.
type BundleCount struct {
	Bundle bundles.Bundle
	Count  int
}

// BundleSummary is what the sidebar shows.
type BundleSummary struct {
	// Counts has an entry for every bundle of the taxonomy, in its order.
	Counts []BundleCount
	// Pending is how many visible messages wait to be sorted.
	Pending int
}

// BundleCounts counts the messages of each bundle among those a query matches (all of them for an empty query). Like a facet, it
// leaves out the query's own bundle: terms, so that choosing one bundle does not make the others vanish. Hidden messages are not
// counted.
func (s *Service) BundleCounts(ctx context.Context, userID int64, text string) (BundleSummary, error) {
	out := BundleSummary{Counts: make([]BundleCount, len(bundles.All))}
	for i, in := range bundles.All {
		out.Counts[i].Bundle = in.Bundle
	}
	root, err := s.parseOptional(text)
	if err != nil {
		return out, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return out, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return out, err
	}
	where, c, err := whereOf(without(root, isTerm("bundle")), s.clock(), sc, viewOf(root))
	if err != nil {
		return out, err
	}
	rows, err := pool.Query(ctx, `select cb.bundle, count(*) from contents c join content_bundles cb on cb.content_id = c.id
where `+where+` and `+visible+` group by cb.bundle`, c.args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			rows.Close()
			return out, err
		}
		for i := range out.Counts {
			if string(out.Counts[i].Bundle) == name {
				out.Counts[i].Count = n
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, pool.QueryRow(ctx, `select count(*) from contents c where `+where+` and `+visible+
		` and c.state = 'text' and not exists (select 1 from content_bundles cb where cb.content_id = c.id)`, c.args...).Scan(&out.Pending)
}

// BundleInfo is the bundle of one message.
type BundleInfo struct {
	Bundle     bundles.Bundle
	Confidence float64
	Why        []string
	// Source is "rules" (the scorer) or "override" (a correction for the sender).
	Source string
	// Sender is the address a correction would be for, and Overridden says it has one.
	Sender     string
	Overridden bool
	ScoredAt   time.Time
}

// BundleOf returns the bundle of a message. A message that is hidden, or not scored yet, has none: ErrNotScored.
func (s *Service) BundleOf(ctx context.Context, userID, contentID int64) (BundleInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return BundleInfo{}, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return BundleInfo{}, err
	}
	where, c, err := whereOf(nil, s.clock(), sc, viewShown)
	if err != nil {
		return BundleInfo{}, err
	}
	var in BundleInfo
	var b string
	err = pool.QueryRow(ctx, `select cb.bundle, cb.confidence, cb.why, cb.source, coalesce(lower(c.from_addr), ''),
  exists (select 1 from bundle_overrides o where o.sender_address = lower(c.from_addr)), cb.scored_at
from contents c join content_bundles cb on cb.content_id = c.id
where c.id = `+c.arg(contentID)+` and `+where, c.args...).Scan(&b, &in.Confidence, &in.Why, &in.Source, &in.Sender, &in.Overridden, &in.ScoredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BundleInfo{}, ErrNotScored
	}
	in.Bundle = bundles.Bundle(b)
	return in, err
}

// Override is a correction for a sender.
type Override struct {
	Sender    string
	Bundle    bundles.Bundle
	CreatedAt time.Time
}

// OverrideResult says what a correction did.
type OverrideResult struct {
	Sender string
	// Bundle is the bundle of the sender's mail now: the correction's, or for a cleared one, what the scorer says (empty when the
	// sender has no mail that can be scored).
	Bundle bundles.Bundle
	// Matched is how many visible messages the sender has, and Changed how many of them are in another bundle than before.
	Matched, Changed int
}

// ListBundleOverrides returns the person's corrections, newest first.
func (s *Service) ListBundleOverrides(ctx context.Context, userID int64) ([]Override, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `select sender_address, bundle, created_at from bundle_overrides order by created_at desc, sender_address`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Override{}
	for rows.Next() {
		var o Override
		var b string
		if err := rows.Scan(&o.Sender, &b, &o.CreatedAt); err != nil {
			return nil, err
		}
		o.Bundle = bundles.Bundle(b)
		out = append(out, o)
	}
	return out, rows.Err()
}

// SetBundleOverride says that mail from a sender is in a bundle. It wins over the scorer for every message from the address, at
// once for the ones that are here and for the ones that come. The result says how many messages changed bundle.
func (s *Service) SetBundleOverride(ctx context.Context, userID int64, sender string, b bundles.Bundle) (OverrideResult, error) {
	sender, err := CleanSender(sender)
	if err != nil {
		return OverrideResult{}, err
	}
	if _, ok := bundles.Parse(string(b)); !ok {
		return OverrideResult{}, ErrBundleName
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return OverrideResult{}, err
	}
	if _, err := pool.Exec(ctx, `insert into bundle_overrides (sender_address, bundle) values ($1, $2)
on conflict (sender_address) do update set bundle = excluded.bundle`, sender, string(b)); err != nil {
		return OverrideResult{}, err
	}
	res, err := s.rescoreSender(ctx, userID, pool, sender)
	res.Bundle = b
	return res, err
}

// ClearBundleOverride takes a correction away and scores the sender's mail by the rules again.
func (s *Service) ClearBundleOverride(ctx context.Context, userID int64, sender string) (OverrideResult, error) {
	sender, err := CleanSender(sender)
	if err != nil {
		return OverrideResult{}, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return OverrideResult{}, err
	}
	tag, err := pool.Exec(ctx, `delete from bundle_overrides where sender_address = $1`, sender)
	if err != nil {
		return OverrideResult{}, err
	}
	if tag.RowsAffected() == 0 {
		return OverrideResult{}, ErrBundleOverrideNotFound
	}
	res, err := s.rescoreSender(ctx, userID, pool, sender)
	if err != nil {
		return res, err
	}
	// What the scorer says of the sender now: the bundle of the newest of their messages.
	var b *string
	_ = pool.QueryRow(ctx, `select cb.bundle from content_bundles cb join contents c on c.id = cb.content_id
where lower(c.from_addr) = $1 order by c.received_at desc limit 1`, sender).Scan(&b)
	if b != nil {
		res.Bundle = bundles.Bundle(*b)
	}
	return res, nil
}

// rescoreSender scores every visible message of a sender again, with the corrections as they are now.
func (s *Service) rescoreSender(ctx context.Context, userID int64, pool *pgxpool.Pool, sender string) (OverrideResult, error) {
	res := OverrideResult{Sender: sender}
	ids, err := s.SelectionIDs(ctx, userID, Selection{Query: `from:"` + sender + `"`}, 1_000_000)
	if err != nil {
		return res, err
	}
	res.Matched = len(ids)
	replies, err := s.replyCounts(ctx, userID, pool)
	if err != nil {
		return res, err
	}
	for i := 0; i < len(ids); i += bundleBatch {
		_, changed, err := s.scoreIDs(ctx, pool, ids[i:min(i+bundleBatch, len(ids))], replies, true)
		res.Changed += changed
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// replyCounts says how many messages the person has sent to each address (its To), from the Sent folder of the index, not
// counting hidden mail. It is the reply history of 06 §2.
func (s *Service) replyCounts(ctx context.Context, userID int64, pool *pgxpool.Pool) (map[string]int, error) {
	sel, args, err := s.selectionSQL(ctx, userID, Selection{Query: "in:sent"})
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `select lower(a->>'addr'), count(distinct c.id)
from (`+sel+`) s join contents c on c.id = s.id
cross join lateral jsonb_array_elements(c.to_addrs) as a
where a->>'addr' is not null group by 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var addr string
		var n int
		if err := rows.Scan(&addr, &n); err != nil {
			return nil, err
		}
		out[addr] = n
	}
	return out, rows.Err()
}

// BundleRun says what one run of the scoring job did.
type BundleRun struct {
	Scored  int           // messages scored or scored again
	Changed int           // of those, the ones now in another bundle than before (or in one for the first time)
	Elapsed time.Duration // wall-clock time of the run
	// Waiting is set when the run was put off: the Sent folder has not been read yet, and reply history would be missing.
	Waiting bool
}

// PerSecond is the speed of the run.
func (r BundleRun) PerSecond() float64 {
	if r.Elapsed <= 0 {
		return 0
	}
	return float64(r.Scored) / r.Elapsed.Seconds()
}

// ScoreBundles scores the messages that need it: those whose text has been read and that have no bundle yet, those scored by an
// older scorer, those whose sender has a correction that the row does not follow, and those scored before the person first wrote to
// the sender. Hidden messages are left alone until they are shown again. It is safe to run at any time, and twice at once.
func (s *Service) ScoreBundles(ctx context.Context, userID int64) (BundleRun, error) {
	start := time.Now()
	var run BundleRun
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return run, err
	}
	// Reply history comes from the Sent folder, which is synced after the inbox: scoring before it is in would call every
	// person you write to a stranger. The next run (the poll comes every two minutes) finds it read.
	var sentPending bool
	if err := pool.QueryRow(ctx, `select exists (select 1 from mailboxes where special_use = 'sent' and not excluded and gone_at is null and last_synced_at is null)`).Scan(&sentPending); err != nil {
		return run, err
	}
	if sentPending {
		run.Waiting = true
		return run, nil
	}
	replies, err := s.replyCounts(ctx, userID, pool)
	if err != nil {
		return run, err
	}
	repliedTo := make([]string, 0, len(replies))
	for a := range replies {
		repliedTo = append(repliedTo, a)
	}
	sel, selArgs, err := s.selectionSQL(ctx, userID, Selection{Query: "in:any"})
	if err != nil {
		return run, err
	}
	after := int64(0)
	for ctx.Err() == nil {
		args := append(append([]any{}, selArgs...), after, int16(bundles.Version), bundleBatch, repliedTo)
		n := len(selArgs)
		rows, err := pool.Query(ctx, fmt.Sprintf(`select s.id from (%s) s join contents c on c.id = s.id
left join content_bundles cb on cb.content_id = c.id
where c.state = 'text' and c.hdr_signals is not null and c.id > $%[2]d and (
  cb.content_id is null
  or (cb.source = 'rules' and cb.scorer_version < $%[3]d)
  or exists (select 1 from bundle_overrides o where o.sender_address = lower(c.from_addr) and (cb.source = 'rules' or cb.bundle <> o.bundle))
  or (cb.source = 'override' and not exists (select 1 from bundle_overrides o where o.sender_address = lower(c.from_addr)))
  or (cb.source = 'rules' and cb.replies = 0 and lower(c.from_addr) = any($%[5]d::text[])))
order by c.id limit $%[4]d`, sel, n+1, n+2, n+3, n+4), args...)
		if err != nil {
			return run, err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return run, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return run, err
		}
		if len(ids) == 0 {
			break
		}
		after = ids[len(ids)-1]
		scored, changed, err := s.scoreIDs(ctx, pool, ids, replies, false)
		run.Scored += scored
		run.Changed += changed
		if err != nil {
			run.Elapsed = time.Since(start)
			return run, err
		}
	}
	run.Elapsed = time.Since(start)
	return run, ctx.Err()
}

// scoreRow is the facts of one message, as the database gives them.
type scoreRow struct {
	id       int64
	msg      bundles.Message
	fromAddr string
	signals  []string
}

// scoreIDs scores the given messages and writes their bundles. The ids must come from the planner (a selection), which is what
// keeps hidden mail out. With clearing, a message that has no features to score by (its text is unread, or its headers) and that
// has a bundle from a correction that no longer exists loses it, so that the job scores it later. It returns how many were
// written and how many of those are in a different bundle than before.
func (s *Service) scoreIDs(ctx context.Context, pool *pgxpool.Pool, ids []int64, replies map[string]int, clearing bool) (written, changed int, err error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	overrides := map[string]bundles.Bundle{}
	orows, err := pool.Query(ctx, `select sender_address, bundle from bundle_overrides`)
	if err != nil {
		return 0, 0, err
	}
	for orows.Next() {
		var a, b string
		if err := orows.Scan(&a, &b); err != nil {
			orows.Close()
			return 0, 0, err
		}
		overrides[a] = bundles.Bundle(b)
	}
	orows.Close()
	if err := orows.Err(); err != nil {
		return 0, 0, err
	}

	rows, err := pool.Query(ctx, `
select c.id, coalesce(lower(c.from_addr), ''), coalesce(c.from_name, ''), c.subject, coalesce(c.snippet, ''), coalesce(c.list_id, ''),
  c.hdr_signals, jsonb_array_length(c.to_addrs), jsonb_array_length(c.cc_addrs),
  (cardinality(c.in_reply_to) > 0 or cardinality(c.references_ids) > 0),
  exists (select 1 from message_locations l join mailboxes m on m.id = l.mailbox_id where l.content_id = c.id and l.expunged_at is null and m.special_use = 'sent'),
  coalesce((select array_agg(a.filename order by a.idx) from attachments a where a.content_id = c.id), '{}'),
  coalesce((select array_agg(a.mime order by a.idx) from attachments a where a.content_id = c.id), '{}'),
  c.state = 'text'
from contents c where c.id = any($1::bigint[])`, ids)
	if err != nil {
		return 0, 0, err
	}
	type out struct {
		ID         int64    `json:"id"`
		Bundle     string   `json:"bundle"`
		Confidence float64  `json:"confidence"`
		Why        []string `json:"why"`
		Source     string   `json:"source"`
		Replies    int      `json:"replies"`
	}
	var results []out
	var unscorable []int64
	for rows.Next() {
		var r scoreRow
		var names, mimes []string
		var to, cc int
		var textRead bool
		if err := rows.Scan(&r.id, &r.fromAddr, &r.msg.FromName, &r.msg.Subject, &r.msg.Snippet, &r.msg.ListID, &r.signals, &to, &cc,
			&r.msg.Threaded, &r.msg.SentByYou, &names, &mimes, &textRead); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if b, ok := overrides[r.fromAddr]; ok && r.fromAddr != "" {
			results = append(results, out{ID: r.id, Bundle: string(b), Confidence: 1, Source: "override", Replies: replies[r.fromAddr],
				Why: []string{"you said mail from " + r.fromAddr + " is " + b.Label()}})
			continue
		}
		if !textRead || r.signals == nil {
			unscorable = append(unscorable, r.id)
			continue
		}
		r.msg.FromAddr, r.msg.ToCount, r.msg.CcCount = r.fromAddr, to, cc
		r.msg.Signals = r.signals
		if r.msg.Signals == nil {
			r.msg.Signals = []string{}
		}
		r.msg.Replies = replies[r.fromAddr]
		for i, n := range names {
			a := bundles.Attachment{Name: n}
			if i < len(mimes) {
				a.Mime = mimes[i]
			}
			r.msg.Attachments = append(r.msg.Attachments, a)
		}
		res := bundles.Score(&r.msg)
		results = append(results, out{ID: r.id, Bundle: string(res.Bundle), Confidence: res.Confidence, Why: res.Why, Source: "rules", Replies: r.msg.Replies})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if clearing && len(unscorable) > 0 {
		// A correction was taken away from mail the scorer cannot read yet: it goes back to having no bundle.
		if _, err := pool.Exec(ctx, `delete from content_bundles where content_id = any($1::bigint[]) and source = 'override'`, unscorable); err != nil {
			return 0, 0, err
		}
	}
	if len(results) == 0 {
		return 0, 0, nil
	}
	before := map[int64]string{}
	brows, err := pool.Query(ctx, `select content_id, bundle from content_bundles where content_id = any($1::bigint[])`, ids)
	if err != nil {
		return 0, 0, err
	}
	for brows.Next() {
		var id int64
		var b string
		if err := brows.Scan(&id, &b); err != nil {
			brows.Close()
			return 0, 0, err
		}
		before[id] = b
	}
	brows.Close()
	if err := brows.Err(); err != nil {
		return 0, 0, err
	}
	j, err := json.Marshal(results)
	if err != nil {
		return 0, 0, err
	}
	wrows, err := pool.Query(ctx, `
insert into content_bundles (content_id, bundle, confidence, why, source, scorer_version, replies, scored_at)
select x.id, x.bundle, x.confidence, x.why, x.source, $2, x.replies, now()
from jsonb_to_recordset($1::jsonb) as x(id bigint, bundle text, confidence real, why text[], source text, replies int)
on conflict (content_id) do update set bundle = excluded.bundle, confidence = excluded.confidence, why = excluded.why,
  source = excluded.source, scorer_version = excluded.scorer_version, replies = excluded.replies, scored_at = excluded.scored_at
where excluded.source = 'override' or content_bundles.source = 'rules'
  or not exists (select 1 from bundle_overrides o join contents c on c.id = content_bundles.content_id where o.sender_address = lower(c.from_addr))
returning content_id, bundle`, j, int16(bundles.Version))
	if err != nil {
		return 0, 0, err
	}
	defer wrows.Close()
	for wrows.Next() {
		var id int64
		var b string
		if err := wrows.Scan(&id, &b); err != nil {
			return written, changed, err
		}
		written++
		if before[id] != b {
			changed++
		}
	}
	return written, changed, wrows.Err()
}
