// Package tokens holds the personal access tokens of the MCP endpoint (docs/spec/10 §2-4): what a token may do (scopes), what it
// may see (restrictions, written as a search that is added to every query it makes), and what it has done (activity). Only a hash
// of a secret is kept, and a secret is shown once.
package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"hash/crc32"
	mrand "math/rand/v2"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Scopes (10 §4). organize:write is opt-in and never pre-ticked (G-35); there is no scope that writes to the mail server.
const (
	ScopeSearch      = "mail:search"
	ScopeRead        = "mail:read"
	ScopeAttachments = "mail:attachments"
	ScopeExport      = "mail:export"
	ScopeOrganize    = "organize:write"
)

// ScopeInfo describes a scope for the person choosing it.
type ScopeInfo struct {
	Name        string
	Description string
	// Default says the scope may be ticked in the form from the start. organize:write never is.
	Default bool
}

// AllScopes are the scopes a token can have today, in the order the form shows them.
var AllScopes = []ScopeInfo{
	{ScopeSearch, "Search, and list lenses, tags and cases, with the title, sender, date and snippet of what it finds.", true},
	{ScopeRead, "Read whole messages and conversations, as text.", true},
	{ScopeAttachments, "List attachments, and read the text of them or fetch them.", false},
	{ScopeExport, "Create exports (EML, MBOX, CSV, PDF and so on) of what it can see.", false},
	{ScopeOrganize, "Add and take off tags, and put messages in cases. Never touches the mail server.", false},
}

// Errors.
var (
	ErrNotFound    = errors.New("tokens: there is no such token")
	ErrName        = errors.New("tokens: a token needs a name of 1 to 80 characters")
	ErrScopes      = errors.New("tokens: a token needs at least one scope that exists")
	ErrScopeGrow   = errors.New("tokens: a token's scopes can only shrink")
	ErrRestriction = errors.New("tokens: that restriction is not valid")
	ErrExpiry      = errors.New("tokens: that expiry is not allowed")
	ErrTooMany     = errors.New("tokens: there are too many tokens")
	ErrInvalid     = errors.New("tokens: the token is not valid")
	ErrDisabled    = errors.New("tokens: tokens are turned off")
)

// MaxPerUser is how many live tokens a person may hold.
const MaxPerUser = 50

// KeepActivity is how many calls of a token are kept.
const KeepActivity = 500

// Restrictions say what a token may see. Each field narrows it; together they are written as one search (Query) that the
// planner adds to everything the token asks for, so that no tool has to remember it.
type Restrictions struct {
	// Lenses: only what one of these lenses shows.
	Lenses []string `json:"lenses,omitempty"`
	// Mailboxes: only what is in one of these folders.
	Mailboxes []string `json:"mailboxes,omitempty"`
	// Cases: only what is in one of these cases.
	Cases []string `json:"cases,omitempty"`
	// ExcludeBundles: nothing that is in one of these bundles ("security").
	ExcludeBundles []string `json:"exclude_bundles,omitempty"`
	// NotBefore: nothing older than this date (2024-01-01).
	NotBefore string `json:"not_before,omitempty"`
}

var dateRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Clean checks the restrictions and returns them tidied.
func (r Restrictions) Clean() (Restrictions, error) {
	clean := func(in []string) ([]string, error) {
		var out []string
		for _, s := range in {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if utf8.RuneCountInString(s) > 120 {
				return nil, ErrRestriction
			}
			for _, c := range s {
				if unicode.IsControl(c) {
					return nil, ErrRestriction
				}
			}
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		if len(out) > 20 {
			return nil, ErrRestriction
		}
		return out, nil
	}
	var err error
	if r.Lenses, err = clean(r.Lenses); err != nil {
		return r, err
	}
	if r.Mailboxes, err = clean(r.Mailboxes); err != nil {
		return r, err
	}
	if r.Cases, err = clean(r.Cases); err != nil {
		return r, err
	}
	if r.ExcludeBundles, err = clean(r.ExcludeBundles); err != nil {
		return r, err
	}
	r.NotBefore = strings.TrimSpace(r.NotBefore)
	if r.NotBefore != "" {
		if !dateRE.MatchString(r.NotBefore) {
			return r, ErrRestriction
		}
		if _, err := time.Parse("2006-01-02", r.NotBefore); err != nil {
			return r, ErrRestriction
		}
	}
	return r, nil
}

// IsZero says nothing is restricted.
func (r Restrictions) IsZero() bool {
	return len(r.Lenses) == 0 && len(r.Mailboxes) == 0 && len(r.Cases) == 0 && len(r.ExcludeBundles) == 0 && r.NotBefore == ""
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Query writes the restrictions as a search in the query language: the parts are joined with AND, the names inside a part with
// OR. Empty when nothing is restricted.
func (r Restrictions) Query() string {
	anyOf := func(field string, names []string) string {
		if len(names) == 0 {
			return ""
		}
		parts := make([]string, len(names))
		for i, n := range names {
			parts[i] = field + ":" + quote(n)
		}
		if len(parts) == 1 {
			return parts[0]
		}
		return "(" + strings.Join(parts, " OR ") + ")"
	}
	var parts []string
	for _, p := range []string{anyOf("lens", r.Lenses), anyOf("in", r.Mailboxes), anyOf("case", r.Cases)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	for _, b := range r.ExcludeBundles {
		parts = append(parts, "-bundle:"+quote(b))
	}
	if r.NotBefore != "" {
		parts = append(parts, "after:"+r.NotBefore)
	}
	return strings.Join(parts, " ")
}

// Token is a token as listed. The secret is not in it.
type Token struct {
	ID           int64
	UserID       int64
	Name         string
	Prefix       string
	Scopes       []string
	Restrictions Restrictions
	CreatedAt    time.Time
	RotatedAt    *time.Time
	ExpiresAt    *time.Time
	RevokedAt    *time.Time
	LastUsedAt   *time.Time
	LastUsedIP   *netip.Addr
	LastClient   string
}

// Principal is who a verified secret stands for.
type Principal struct {
	TokenID      int64
	UserID       int64
	Name         string
	Scopes       []string
	Restrictions Restrictions
	ExpiresAt    *time.Time
}

// Has says the token has a scope.
func (p Principal) Has(scope string) bool { return slices.Contains(p.Scopes, scope) }

// Config is what the administrator decides (10 §3).
type Config struct {
	// Disabled turns personal access tokens off: none can be made and none is accepted.
	Disabled bool
	// MaxLifetime is the longest a token may live. Zero means a year.
	MaxLifetime time.Duration
	// AllowNoExpiry lets a token be made with no end.
	AllowNoExpiry bool
}

// Service keeps the tokens in the control database.
type Service struct {
	pool *pgxpool.Pool
	cfg  Config
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

// New makes a Service.
func New(pool *pgxpool.Pool, cfg Config) *Service {
	if cfg.MaxLifetime <= 0 {
		cfg.MaxLifetime = 365 * 24 * time.Hour
	}
	return &Service{pool: pool, cfg: cfg}
}

// Config returns the settings, for the form.
func (s *Service) Config() Config { return s.cfg }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

const secretPrefix = "frk_pat_"

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newSecret makes a secret: frk_pat_, 32 random bytes in base32 (lower case), and a checksum of six characters, so that a
// scanner can tell a token from noise without asking the server.
func newSecret() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	body := strings.ToLower(b32.EncodeToString(b[:]))
	return secretPrefix + body + checksum(body)
}

func checksum(body string) string {
	sum := crc32.ChecksumIEEE([]byte(secretPrefix + body))
	return strings.ToLower(b32.EncodeToString([]byte{byte(sum >> 24), byte(sum >> 16), byte(sum >> 8), byte(sum)}))[:6]
}

// Looks says a string has the shape of a token, with the right checksum. It says nothing about whether it is one.
func Looks(secret string) bool {
	rest, ok := strings.CutPrefix(secret, secretPrefix)
	if !ok || len(rest) != 52+6 {
		return false
	}
	return checksum(rest[:52]) == rest[52:]
}

func hashOf(secret string) []byte { h := sha256.Sum256([]byte(secret)); return h[:] }

func displayPrefix(secret string) string { return secret[:len(secretPrefix)+4] }

// CreateParams are what a person chooses.
type CreateParams struct {
	Name         string
	Scopes       []string
	Restrictions Restrictions
	// ExpiresIn is how long the token lives. Zero means it has no end, if the administrator allows that.
	ExpiresIn time.Duration
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return "", ErrName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrName
		}
	}
	return name, nil
}

func cleanScopes(in []string) ([]string, error) {
	var out []string
	for _, sc := range in {
		if !slices.ContainsFunc(AllScopes, func(i ScopeInfo) bool { return i.Name == sc }) {
			return nil, ErrScopes
		}
		if !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		return nil, ErrScopes
	}
	order := func(s string) int { return slices.IndexFunc(AllScopes, func(i ScopeInfo) bool { return i.Name == s }) }
	slices.SortFunc(out, func(a, b string) int { return order(a) - order(b) })
	return out, nil
}

// Create makes a token for a person. The secret is returned here and nowhere else.
func (s *Service) Create(ctx context.Context, userID int64, p CreateParams) (Token, string, error) {
	if s.cfg.Disabled {
		return Token{}, "", ErrDisabled
	}
	name, err := cleanName(p.Name)
	if err != nil {
		return Token{}, "", err
	}
	scopes, err := cleanScopes(p.Scopes)
	if err != nil {
		return Token{}, "", err
	}
	restr, err := p.Restrictions.Clean()
	if err != nil {
		return Token{}, "", err
	}
	var expires *time.Time
	switch {
	case p.ExpiresIn < 0 || p.ExpiresIn > s.cfg.MaxLifetime:
		return Token{}, "", ErrExpiry
	case p.ExpiresIn == 0 && !s.cfg.AllowNoExpiry:
		return Token{}, "", ErrExpiry
	case p.ExpiresIn > 0:
		t := s.now().Add(p.ExpiresIn)
		expires = &t
	}
	var n int
	if err := s.pool.QueryRow(ctx, `select count(*) from api_tokens where user_id = $1 and revoked_at is null`, userID).Scan(&n); err != nil {
		return Token{}, "", err
	}
	if n >= MaxPerUser {
		return Token{}, "", ErrTooMany
	}
	secret := newSecret()
	rj, _ := json.Marshal(restr)
	var id int64
	err = s.pool.QueryRow(ctx, `insert into api_tokens (user_id, name, prefix, secret_hash, scopes, restrictions, expires_at, created_at)
values ($1, $2, $3, $4, $5, $6, $7, $8) returning id`, userID, name, displayPrefix(secret), hashOf(secret), scopes, rj, expires, s.now()).Scan(&id)
	if err != nil {
		return Token{}, "", err
	}
	t, err := s.Get(ctx, userID, id)
	return t, secret, err
}

const cols = `id, user_id, name, prefix, scopes, restrictions, created_at, rotated_at, expires_at, revoked_at, last_used_at, last_used_ip, coalesce(last_client, '')`

func scan(row pgx.Row) (Token, error) {
	var t Token
	var rj []byte
	if err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scopes, &rj, &t.CreatedAt, &t.RotatedAt, &t.ExpiresAt, &t.RevokedAt, &t.LastUsedAt, &t.LastUsedIP, &t.LastClient); err != nil {
		return Token{}, err
	}
	_ = json.Unmarshal(rj, &t.Restrictions)
	return t, nil
}

// Get returns one of a person's tokens.
func (s *Service) Get(ctx context.Context, userID, id int64) (Token, error) {
	t, err := scan(s.pool.QueryRow(ctx, `select `+cols+` from api_tokens where id = $1 and user_id = $2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	return t, err
}

// List returns a person's tokens, the live ones first, newest first. A revoked token is listed for a month, so that the list says
// what became of it.
func (s *Service) List(ctx context.Context, userID int64) ([]Token, error) {
	rows, err := s.pool.Query(ctx, `select `+cols+` from api_tokens where user_id = $1 and (revoked_at is null or revoked_at > $2)
order by revoked_at is not null, created_at desc`, userID, s.now().Add(-30*24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Revoke ends a token at once: the next call with it is refused.
func (s *Service) Revoke(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `update api_tokens set revoked_at = $3 where id = $1 and user_id = $2 and revoked_at is null`, id, userID, s.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeAll ends every token of a person (an administrator's tool, and the person's own "revoke all"). It returns how many.
func (s *Service) RevokeAll(ctx context.Context, userID int64) (int, error) {
	tag, err := s.pool.Exec(ctx, `update api_tokens set revoked_at = $2 where user_id = $1 and revoked_at is null`, userID, s.now())
	return int(tag.RowsAffected()), err
}

// Rotate gives a token a new secret and keeps its settings. The old secret stops working at once.
func (s *Service) Rotate(ctx context.Context, userID, id int64) (Token, string, error) {
	if s.cfg.Disabled {
		return Token{}, "", ErrDisabled
	}
	secret := newSecret()
	tag, err := s.pool.Exec(ctx, `update api_tokens set secret_hash = $3, prefix = $4, rotated_at = $5
where id = $1 and user_id = $2 and revoked_at is null`, id, userID, hashOf(secret), displayPrefix(secret), s.now())
	if err != nil {
		return Token{}, "", err
	}
	if tag.RowsAffected() == 0 {
		return Token{}, "", ErrNotFound
	}
	t, err := s.Get(ctx, userID, id)
	return t, secret, err
}

// Update changes what a token may see, and takes scopes away. Scopes can only shrink (10 §3): a token that needs more is a new token.
func (s *Service) Update(ctx context.Context, userID, id int64, name *string, scopes []string, restr *Restrictions) (Token, error) {
	cur, err := s.Get(ctx, userID, id)
	if err != nil {
		return Token{}, err
	}
	if cur.RevokedAt != nil {
		return Token{}, ErrNotFound
	}
	newName := cur.Name
	if name != nil {
		if newName, err = cleanName(*name); err != nil {
			return Token{}, err
		}
	}
	newScopes := cur.Scopes
	if scopes != nil {
		if newScopes, err = cleanScopes(scopes); err != nil {
			return Token{}, err
		}
		for _, sc := range newScopes {
			if !slices.Contains(cur.Scopes, sc) {
				return Token{}, ErrScopeGrow
			}
		}
	}
	newRestr := cur.Restrictions
	if restr != nil {
		if newRestr, err = restr.Clean(); err != nil {
			return Token{}, err
		}
	}
	rj, _ := json.Marshal(newRestr)
	if _, err := s.pool.Exec(ctx, `update api_tokens set name = $3, scopes = $4, restrictions = $5 where id = $1 and user_id = $2`, id, userID, newName, newScopes, rj); err != nil {
		return Token{}, err
	}
	return s.Get(ctx, userID, id)
}

// Verify checks a secret and says who it stands for. Every check is made on every call: a revoked or expired token, a disabled
// person, or a token turned off by the administrator is refused at the next request (10 §2). Every failure is the same error, so that
// a caller learns nothing about why.
func (s *Service) Verify(ctx context.Context, secret string) (Principal, error) {
	if s.cfg.Disabled || !Looks(secret) {
		return Principal{}, ErrInvalid
	}
	var p Principal
	var rj []byte
	var status string
	err := s.pool.QueryRow(ctx, `select t.id, t.user_id, t.name, t.scopes, t.restrictions, t.expires_at, u.status
from api_tokens t join users u on u.id = t.user_id
where t.secret_hash = $1 and t.revoked_at is null and (t.expires_at is null or t.expires_at > $2)`, hashOf(secret), s.now()).
		Scan(&p.TokenID, &p.UserID, &p.Name, &p.Scopes, &rj, &p.ExpiresAt, &status)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && status != "active" {
		return Principal{}, ErrInvalid
	}
	if err != nil {
		return Principal{}, err
	}
	_ = json.Unmarshal(rj, &p.Restrictions)
	return p, nil
}

// Touch records that a token was used: when, from where and by which client. It is not worth a write on every call, so it waits a
// minute between writes for the same token.
func (s *Service) Touch(ctx context.Context, p Principal, ip *netip.Addr, client string) {
	client = truncate(client, 120)
	_, _ = s.pool.Exec(ctx, `update api_tokens set last_used_at = $2::timestamptz, last_used_ip = $3::inet, last_client = nullif($4::text, '')
where id = $1 and (last_used_at is null or last_used_at < $2::timestamptz - interval '1 minute' or last_client is distinct from nullif($4::text, ''))`, p.TokenID, s.now(), ip, client)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// Activity is one call of a token.
type Activity struct {
	ID        int64
	At        time.Time
	Tool      string
	Summary   string
	Results   *int
	LatencyMS int
	OK        bool
	Error     string
}

// Record writes a call into the token's activity, keeping the last KeepActivity. The summary is the arguments, shortened; it must
// never hold a message's content.
func (s *Service) Record(ctx context.Context, p Principal, a Activity) {
	_, err := s.pool.Exec(ctx, `insert into api_token_activity (token_id, at, tool, summary, results, latency_ms, ok, error) values ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''))`,
		p.TokenID, s.now(), truncate(a.Tool, 60), truncate(a.Summary, 300), a.Results, a.LatencyMS, a.OK, truncate(a.Error, 300))
	if err != nil {
		return
	}
	// Trimmed now and then, not on every call.
	if mrand.IntN(16) == 0 {
		s.trim(ctx, p.TokenID)
	}
}

func (s *Service) trim(ctx context.Context, tokenID int64) {
	_, _ = s.pool.Exec(ctx, `delete from api_token_activity where token_id = $1 and id < (select id from api_token_activity where token_id = $1 order by id desc offset $2 limit 1)`, tokenID, KeepActivity)
}

// ActivityOf returns the last calls of one of a person's tokens, newest first.
func (s *Service) ActivityOf(ctx context.Context, userID, tokenID int64, limit int) ([]Activity, error) {
	if _, err := s.Get(ctx, userID, tokenID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > KeepActivity {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `select id, at, tool, summary, results, latency_ms, ok, coalesce(error, '') from api_token_activity where token_id = $1 order by id desc limit $2`, tokenID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.At, &a.Tool, &a.Summary, &a.Results, &a.LatencyMS, &a.OK, &a.Error); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Counts returns how many live tokens each person has, for the administrator. Never the secrets.
func (s *Service) Counts(ctx context.Context) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `select user_id, count(*) from api_tokens where revoked_at is null and (expires_at is null or expires_at > now()) group by 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
