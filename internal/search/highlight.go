package search

import (
	"context"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Highlights: where the words of the query are in the subject and in the text of each hit, so that the list can show
// why a message matched. They are worked out for the page of hits only, in a second statement, so that the search
// itself never pays for them.
//
// Postgres marks the words with two control characters, never with markup, and they are turned into parts here: the
// text of the message is never given to a browser as anything but text.

// Part is a stretch of text, and whether it is one of the words searched for.
type Part struct {
	Text  string
	Match bool
}

const (
	hlStart = "\x01"
	hlStop  = "\x02"
	// highlightChars is how much of a text is looked through for the words. A match further in leaves the stored snippet.
	highlightChars = 60_000
)

var spaces = regexp.MustCompile(`\s+`)

// highlightOptions: a few words around each match, two fragments at most.
const highlightOptions = "StartSel=\x01, StopSel=\x02, MaxFragments=2, MaxWords=32, MinWords=14, ShortWord=2, FragmentDelimiter= … "

// highlight fills the Parts of the hits. words is what planning found to rank by; with none there is nothing to mark.
// A hit with no match found in its text (the match was in the people, in the attachment's name, or beyond the part
// looked through) keeps the snippet it has.
func highlight(ctx context.Context, pool *pgxpool.Pool, hits []Hit, words []string) error {
	if len(words) == 0 || len(hits) == 0 {
		return nil
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	rows, err := pool.Query(ctx, `
select c.id,
  ts_headline('english', translate(c.subject, E'\x01\x02', ''), q.query, 'StartSel=' || chr(1) || ', StopSel=' || chr(2) || ', HighlightAll=true'),
  ts_headline('english', translate(left(coalesce(c.body_text, '') || E'\n' || coalesce(c.attachment_text, ''), $3), E'\x01\x02', ''), q.query, $4)
from contents c, (select websearch_to_tsquery('english', $2) as query) q
where c.id = any($1::bigint[])`, ids, strings.Join(words, " "), highlightChars, highlightOptions)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pair struct{ subject, text string }
	got := make(map[int64]pair, len(hits))
	for rows.Next() {
		var id int64
		var p pair
		if err := rows.Scan(&id, &p.subject, &p.text); err != nil {
			return err
		}
		got[id] = p
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range hits {
		p, ok := got[hits[i].ID]
		if !ok {
			continue
		}
		if parts, found := partsOf(p.subject); found {
			hits[i].SubjectParts = parts
		}
		if parts, found := partsOf(p.text); found {
			hits[i].SnippetParts = parts
			hits[i].Snippet = plain(parts)
		}
	}
	return nil
}

// partsOf splits a headline at the marks. It reports whether any word was marked: a headline with none is only the start
// of the text, which the stored snippet already is.
func partsOf(headline string) ([]Part, bool) {
	var parts []Part
	found := false
	rest := headline
	for rest != "" {
		start := strings.Index(rest, hlStart)
		if start < 0 {
			parts = addPart(parts, rest, false)
			break
		}
		parts = addPart(parts, rest[:start], false)
		rest = rest[start+len(hlStart):]
		stop := strings.Index(rest, hlStop)
		if stop < 0 {
			parts = addPart(parts, rest, true)
			found = true
			break
		}
		parts = addPart(parts, rest[:stop], true)
		found = true
		rest = rest[stop+len(hlStop):]
	}
	return parts, found
}

// addPart appends text to the parts with its white space collapsed, joining it to the part before when they are alike.
func addPart(parts []Part, text string, match bool) []Part {
	text = strings.ReplaceAll(strings.ReplaceAll(text, hlStart, ""), hlStop, "")
	text = spaces.ReplaceAllString(text, " ")
	if text == "" {
		return parts
	}
	if n := len(parts); n > 0 && parts[n-1].Match == match {
		parts[n-1].Text += text
		return parts
	}
	if n := len(parts); n == 0 {
		text = strings.TrimLeft(text, " ")
	}
	return append(parts, Part{Text: text, Match: match})
}

// plain joins parts back into text.
func plain(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return strings.TrimSpace(b.String())
}
