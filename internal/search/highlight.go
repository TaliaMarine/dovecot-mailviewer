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

// highlightConfigs are the stemmers a message may have matched in, tried in order: the words of a Dutch subject are not marked
// by the English stemmer. A hit takes the first one that marks something.
var highlightConfigs = []string{"english", "dutch", "french"}

// highlight fills the Parts of the hits. words is what planning found to rank by; with none there is nothing to mark.
// A hit with no marked word in its text (the match was in the people, in the attachment's name, or beyond the part
// looked through) keeps the snippet it has.
func highlight(ctx context.Context, pool *pgxpool.Pool, hits []Hit, words []string) error {
	if len(words) == 0 || len(hits) == 0 {
		return nil
	}
	query := strings.Join(words, " ")
	for _, config := range highlightConfigs {
		var ids []int64
		for _, h := range hits {
			if len(h.SubjectParts) == 0 || len(h.SnippetParts) == 0 {
				ids = append(ids, h.ID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		got, err := headlines(ctx, pool, ids, config, query)
		if err != nil {
			return err
		}
		for i := range hits {
			p, ok := got[hits[i].ID]
			if !ok {
				continue
			}
			if len(hits[i].SubjectParts) == 0 {
				if parts, found := partsOf(p.subject); found {
					hits[i].SubjectParts = parts
				}
			}
			if len(hits[i].SnippetParts) == 0 {
				if parts, found := partsOf(p.text); found {
					hits[i].SnippetParts = parts
					hits[i].Snippet = plain(parts)
				}
			}
		}
	}
	return nil
}

type headline struct{ subject, text string }

// headlines marks the words of the query in the subject and in the text of each message, with one stemmer.
func headlines(ctx context.Context, pool *pgxpool.Pool, ids []int64, config, query string) (map[int64]headline, error) {
	rows, err := pool.Query(ctx, `
select c.id,
  ts_headline($5::text::regconfig, translate(frk_fold(c.subject), E'\x01\x02', ''), q.query, 'StartSel=' || chr(1) || ', StopSel=' || chr(2) || ', HighlightAll=true'),
  ts_headline($5::text::regconfig, translate(left(frk_fold(coalesce(c.body_text, '') || E'\n' || coalesce(c.attachment_text, '')), $3), E'\x01\x02', ''), q.query, $4)
from contents c, (select websearch_to_tsquery($5::text::regconfig, frk_fold($2)) as query) q
where c.id = any($1::bigint[])`, ids, query, highlightChars, highlightOptions, config)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	got := make(map[int64]headline, len(ids))
	for rows.Next() {
		var id int64
		var h headline
		if err := rows.Scan(&id, &h.subject, &h.text); err != nil {
			return nil, err
		}
		got[id] = h
	}
	return got, rows.Err()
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
