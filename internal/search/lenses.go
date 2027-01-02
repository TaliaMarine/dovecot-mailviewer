package search

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
	udb "github.com/TaliaMarine/dovecot-mailviewer/internal/userdb/db"
)

// Lenses (docs/spec/05 §6): saved queries that live in the sidebar with a count, what is new since they were last looked
// at, and a 12-week sparkline. A lens is only its query. Everything about it is worked out when it is asked for, through
// the same planner as a search, so it is always current and never shows what is ignored.

// Errors.
var (
	// ErrLensName means a lens needs a name.
	ErrLensName = errors.New("search: a lens needs a name")
	// ErrLensExists means another lens has that name (names are what other lenses refer to, and are not case-sensitive).
	ErrLensExists = errors.New("search: a lens with that name exists already")
)

// SparkWeeks is how many weeks the sparkline of a lens covers.
const SparkWeeks = 12

// LensInfo is a lens with what it matches.
type LensInfo struct {
	ID           int64
	Name         string
	Query        string
	CreatedAt    time.Time
	LastViewedAt *time.Time
	Count        int             // messages the lens shows now
	New          int             // of those, the ones that arrived since it was last looked at
	Weeks        [SparkWeeks]int // arrivals per week, the oldest week first
	// Problem is why the lens cannot be counted, when it cannot: it refers to a lens that is gone, say. The counts are 0.
	Problem string
}

// LensTemplate is a lens a person can start from.
type LensTemplate struct {
	Name  string
	Query string
}

// Templates are the lenses offered ready-made. The spec's list (05 §6) also has Receipts, Security alerts and Newsletters I never open;
// those need bundles, which do not exist yet, so they are not offered. Waiting on others, Needs reply and VIPs come from the follow-up
// radar and the VIP marks (radar.go). A test compiles every template here, so none can be offered that does not work.
func Templates() []LensTemplate {
	return append([]LensTemplate{
		{Name: "Attachments this month", Query: "has:attachment newer:30d"},
		{Name: "Large mail", Query: "size:>5MB"},
		{Name: "Flagged", Query: "is:flagged"},
	}, radarTemplates()...)
}

// lensRoots reads the lenses a query may refer to, by lower-case name. A lens that no longer parses is left out: the
// list shows it as a problem.
func (s *Service) lensRoots(ctx context.Context, userID int64) (map[string]query.Node, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListLenses(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]query.Node, len(rows))
	for _, r := range rows {
		if parsed, err := query.Parse(r.QueryText); err == nil {
			out[strings.ToLower(r.Name)] = parsed.Root
		}
	}
	return out, nil
}

// scope reads what a query is planned against: the active ignore rules and the lenses.
func (s *Service) scope(ctx context.Context, userID int64) (scope, error) {
	rules, err := s.activeRules(ctx, userID)
	if err != nil {
		return scope{}, err
	}
	lenses, err := s.lensRoots(ctx, userID)
	if err != nil {
		return scope{}, err
	}
	sc := scope{rules: rules, lenses: lenses, self: s.selfOf(ctx, userID)}
	if err := agentScope(ctx, &sc); err != nil {
		return scope{}, err
	}
	return sc, nil
}

// lens writes another lens into this query (nested lenses, 05 §6). A lens that refers back to itself, directly or through
// others, is refused with the chain that does it.
func (c *compiler) lens(n *query.Field) (string, error) {
	name := strings.ToLower(n.Value)
	root, ok := c.sc.lenses[name]
	if !ok {
		return "", &query.Error{At: n.At, Msg: "no lens is called that"}
	}
	if slices.Contains(c.lensing, name) {
		chain := append(slices.Clone(c.lensing), name)
		return "", &query.Error{At: n.At, Msg: "this lens refers back to itself: " + strings.Join(chain, " → ")}
	}
	c.lensing = append(c.lensing, name)
	defer func() { c.lensing = c.lensing[:len(c.lensing)-1] }()
	w, err := c.node(root)
	if err != nil {
		var qe *query.Error
		if errors.As(err, &qe) {
			// The place in the lens's own text means nothing in this query: say which lens, and why.
			return "", &query.Error{At: n.At, Msg: fmt.Sprintf("the lens %s does not work: %s", n.Value, qe.Msg)}
		}
		return "", err
	}
	return "(" + w + ")", nil
}

// whereOfLens compiles a lens's own condition. The lens is already being expanded, so a reference to itself is a cycle.
func whereOfLens(name string, root query.Node, now time.Time, sc scope) (string, *compiler, error) {
	c := &compiler{now: now, sc: sc, view: viewShown, lensing: []string{strings.ToLower(name)}}
	w, err := c.node(root)
	if err != nil {
		return "", c, err
	}
	vis, err := c.visibility()
	if err != nil {
		return "", c, err
	}
	return "(" + w + ") and " + vis, c, nil
}

// checkLens validates a lens a person has written, before it is stored: it must parse, must not show hidden mail, and
// must compile with the other lenses as they are (which finds a cycle).
func (s *Service) checkLens(ctx context.Context, userID int64, name, text string) (query.Query, error) {
	if strings.TrimSpace(name) == "" {
		return query.Query{}, ErrLensName
	}
	if len([]rune(strings.TrimSpace(name))) > 100 {
		return query.Query{}, ErrLensName
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return query.Query{}, ErrEmptyQuery
	}
	if len(text) > MaxQueryBytes {
		return query.Query{}, errTooLong
	}
	parsed, err := query.Parse(text)
	if err != nil {
		return query.Query{}, err
	}
	if mentionsIgnored(parsed.Root, false) {
		return query.Query{}, &query.Error{Msg: "a lens does not show hidden mail: leave is:ignored and in:ignored out"}
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return query.Query{}, err
	}
	// The lens as it will be: replacing any lens of the same name, so that a reference to itself is found.
	lenses := make(map[string]query.Node, len(sc.lenses)+1)
	for k, v := range sc.lenses {
		lenses[k] = v
	}
	lenses[strings.ToLower(strings.TrimSpace(name))] = parsed.Root
	sc.lenses = lenses
	if _, _, err := whereOfLens(strings.TrimSpace(name), parsed.Root, s.clock(), sc); err != nil {
		return query.Query{}, err
	}
	return parsed, nil
}

// ListLenses returns the lenses, oldest first, each with what it matches now.
func (s *Service) ListLenses(ctx context.Context, userID int64) ([]LensInfo, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListLenses(ctx)
	if err != nil {
		return nil, err
	}
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]LensInfo, 0, len(rows))
	for _, r := range rows {
		info, err := s.lensInfo(ctx, pool, sc, r)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// lensInfo counts one lens. A lens that cannot be planned is reported as a problem, with zero counts: one broken lens
// must not take the whole list with it.
func (s *Service) lensInfo(ctx context.Context, pool *pgxpool.Pool, sc scope, r udb.Lense) (LensInfo, error) {
	info := LensInfo{ID: r.ID, Name: r.Name, Query: r.QueryText, CreatedAt: r.CreatedAt, LastViewedAt: r.LastViewedAt}
	parsed, err := query.Parse(r.QueryText)
	if err != nil {
		info.Problem = err.Error()
		return info, nil
	}
	now := s.clock()
	where, c, err := whereOfLens(r.Name, parsed.Root, now, sc)
	if err != nil {
		var qe *query.Error
		if errors.As(err, &qe) {
			info.Problem = qe.Msg
			return info, nil
		}
		return info, err
	}
	since := c.arg(r.LastViewedAt) // nil until the lens has been looked at: then nothing is new
	if err := pool.QueryRow(ctx, fmt.Sprintf(
		"select count(*), count(*) filter (where %s::timestamptz is not null and c.received_at > %s::timestamptz) from contents c where %s and %s",
		since, since, where, visible), c.args...).Scan(&info.Count, &info.New); err != nil {
		return info, err
	}
	// Arrivals per week over the last twelve, this week last.
	w, wc, err := whereOfLens(r.Name, parsed.Root, now, sc)
	if err != nil {
		return info, err
	}
	at := wc.arg(now)
	rows, err := pool.Query(ctx, fmt.Sprintf(`select floor(extract(epoch from (%s::timestamptz - c.received_at)) / 604800)::int, count(*)
from contents c where %s and %s and c.received_at <= %s::timestamptz and c.received_at > %s::timestamptz - interval '%d days'
group by 1`, at, w, visible, at, at, SparkWeeks*7), wc.args...)
	if err != nil {
		return info, err
	}
	defer rows.Close()
	for rows.Next() {
		var week, n int
		if err := rows.Scan(&week, &n); err != nil {
			return info, err
		}
		if week >= 0 && week < SparkWeeks {
			info.Weeks[SparkWeeks-1-week] = n
		}
	}
	return info, rows.Err()
}

// CreateLens saves a query as a lens. It counts as looked at, so what is new is counted from now on.
func (s *Service) CreateLens(ctx context.Context, userID int64, name, text string) (LensInfo, error) {
	if _, err := s.checkLens(ctx, userID, name, text); err != nil {
		return LensInfo{}, err
	}
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return LensInfo{}, err
	}
	row, err := q.InsertLens(ctx, udb.InsertLensParams{Name: strings.TrimSpace(name), QueryText: strings.TrimSpace(text)})
	if err != nil {
		return LensInfo{}, lensStoreError(err)
	}
	return s.statsFor(ctx, userID, row)
}

// UpdateLens renames a lens, changes its query, or both. A nil argument leaves that part as it is.
func (s *Service) UpdateLens(ctx context.Context, userID, id int64, name, text *string) (LensInfo, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return LensInfo{}, err
	}
	cur, err := q.GetLens(ctx, id)
	if err != nil {
		return LensInfo{}, err
	}
	newName, newText := cur.Name, cur.QueryText
	if name != nil {
		newName = *name
	}
	if text != nil {
		newText = *text
	}
	if _, err := s.checkLens(ctx, userID, newName, newText); err != nil {
		return LensInfo{}, err
	}
	row, err := q.UpdateLens(ctx, udb.UpdateLensParams{ID: id, Name: strings.TrimSpace(newName), QueryText: strings.TrimSpace(newText)})
	if err != nil {
		return LensInfo{}, lensStoreError(err)
	}
	return s.statsFor(ctx, userID, row)
}

// DeleteLens removes a lens. Lenses that referred to it show a problem until they are changed.
func (s *Service) DeleteLens(ctx context.Context, userID, id int64) error {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return err
	}
	n, err := q.DeleteLens(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// ViewLens notes that the person has looked at a lens: what is new is counted from now on. It returns the lens as it is
// after that.
func (s *Service) ViewLens(ctx context.Context, userID, id int64) (LensInfo, error) {
	q, err := s.Users.Queries(ctx, userID)
	if err != nil {
		return LensInfo{}, err
	}
	row, err := q.GetLens(ctx, id)
	if err != nil {
		return LensInfo{}, err
	}
	info, err := s.statsFor(ctx, userID, row)
	if err != nil {
		return LensInfo{}, err
	}
	if info.Problem == "" {
		if err := q.MarkLensViewed(ctx, udb.MarkLensViewedParams{ID: id, LastCount: pgtype.Int4{Int32: int32(info.Count), Valid: true}}); err != nil {
			return LensInfo{}, err
		}
		now := s.clock()
		info.New, info.LastViewedAt = 0, &now
	}
	return info, nil
}

// statsFor counts a stored lens.
func (s *Service) statsFor(ctx context.Context, userID int64, r udb.Lense) (LensInfo, error) {
	pool, err := s.Users.For(ctx, userID)
	if err != nil {
		return LensInfo{}, err
	}
	sc, err := s.scope(ctx, userID)
	if err != nil {
		return LensInfo{}, err
	}
	return s.lensInfo(ctx, pool, sc, r)
}

// lensStoreError says a taken name as such.
func lensStoreError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrLensExists
	}
	return err
}
