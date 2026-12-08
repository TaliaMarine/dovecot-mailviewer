package search

import (
	"strings"
	"unicode/utf16"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// Chips (docs/spec/05 §7): each clause of a query as a unit that can be removed, negated or edited. The parser knows
// where every clause is, so the edited texts come from here, and a browser never has to guess byte offsets in a
// string it counts differently.

// Chip is one top-level clause of a query. Clauses are joined by an implicit AND; an OR, a group or a negated word is
// one clause.
type Chip struct {
	// Text is the clause as written.
	Text string
	// Kind is "word", "phrase", "field", "or" or "group".
	Kind string
	// Field and Value are set for a field term (also a negated one): `from` and `alice`.
	Field, Value string
	// Negated is true for a clause with a minus in front of it.
	Negated bool
	// From and To are where the clause is in the query, in UTF-16 code units: what a text input's selection counts.
	From, To int
	// Without is the query with this clause taken out.
	Without string
	// Flipped is the query with this clause negated, or with its minus taken off. Empty when the clause cannot be
	// negated (an OR, or a group).
	Flipped string
}

// Chips cuts a query into its clauses. A query that cannot be parsed returns the parser's *query.Error. An empty query
// has no clauses.
func Chips(text string) ([]Chip, error) {
	if strings.TrimSpace(text) == "" {
		return []Chip{}, nil
	}
	q, err := query.Parse(text)
	if err != nil {
		return nil, err
	}
	var nodes []query.Node
	if and, ok := q.Root.(*query.And); ok {
		nodes = and.Children
	} else if q.Root != nil {
		nodes = []query.Node{q.Root}
	}
	out := make([]Chip, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, chipOf(text, n))
	}
	return out, nil
}

func chipOf(text string, n query.Node) Chip {
	at := n.Where()
	c := Chip{
		Text:    text[at.Start:at.End],
		From:    utf16Len(text[:at.Start]),
		To:      utf16Len(text[:at.End]),
		Without: cutOut(text, at),
	}
	inner := n
	if not, ok := n.(*query.Not); ok {
		c.Negated = true
		inner = not.Child
	}
	switch v := inner.(type) {
	case *query.Text:
		c.Kind = "word"
		if v.Quoted {
			c.Kind = "phrase"
		}
		c.Value = v.Value
	case *query.Field:
		c.Kind, c.Field, c.Value = "field", v.Name, v.Value
	case *query.Or:
		c.Kind = "or"
	default:
		c.Kind = "group"
	}
	switch {
	case c.Negated:
		// Take the minus off: it is the first character of the clause.
		c.Flipped = strings.TrimSpace(text[:at.Start] + text[at.Start+1:])
	case c.Kind == "word" || c.Kind == "phrase" || c.Kind == "field":
		c.Flipped = text[:at.Start] + "-" + text[at.Start:]
	}
	return c
}

// cutOut cuts a clause out of the query, with one of the spaces next to it, so that the rest is written as it was.
func cutOut(text string, at query.Span) string {
	start, end := at.Start, at.End
	switch {
	case start > 0 && text[start-1] == ' ':
		start--
	case end < len(text) && text[end] == ' ':
		end++
	}
	return strings.TrimSpace(text[:start] + text[end:])
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }
