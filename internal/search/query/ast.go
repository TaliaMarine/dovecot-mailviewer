// Package query parses the search language of docs/spec/05 §1 into an AST, and prints an AST back as text.
//
// The text is the canonical form people edit: `from:alice "budget review" -tag:done (invoice OR receipt)`. The AST is
// the form every other part of the app works with (the search planner, lenses, report scopes, MCP). Parsing,
// printing and parsing again gives back the same tree, so a lens stored as text and read back is exactly the query
// its author wrote.
//
// This package knows the grammar, not what the fields mean. Whether `is:unread` or `thread:` can be answered is the
// planner's business (internal/search), so the language can grow without changing its parser.
package query

import "fmt"

// Version is the AST version. A stored query carries it, so that an old query can be migrated forward when the
// language changes (05 §1).
const Version = 1

// Query is a parsed search.
type Query struct {
	V    int // always Version
	Root Node
}

// Span is where a node is in the text, as byte offsets: [Start, End).
type Span struct{ Start, End int }

// Node is one part of a query.
type Node interface {
	// Where returns the part of the text the node came from.
	Where() Span
	isNode()
}

// Text is a word or a phrase with no field: a full-text match across the message.
type Text struct {
	Value  string
	Quoted bool // written in double quotes
	At     Span
}

// Field is a `name:value` term. The value is kept as written (">5MB", "2025-03-01", "Projects/Q4"); the planner
// reads it.
type Field struct {
	Name   string
	Value  string
	Quoted bool
	At     Span
}

// Not is a term with a leading minus: everything it matches is left out.
type Not struct {
	Child Node
	At    Span
}

// And matches when every child matches. `a b` and `a AND b` are the same thing.
type And struct {
	Children []Node
	At       Span
}

// Or matches when any child matches. OR binds tighter than the implicit AND, so `a b OR c` is `a AND (b OR c)`.
type Or struct {
	Children []Node
	At       Span
}

// Group is a parenthesised part. It is kept in the tree so that printing the query gives back the same parentheses.
type Group struct {
	Child Node
	At    Span
}

func (n *Text) Where() Span  { return n.At }
func (n *Field) Where() Span { return n.At }
func (n *Not) Where() Span   { return n.At }
func (n *And) Where() Span   { return n.At }
func (n *Or) Where() Span    { return n.At }
func (n *Group) Where() Span { return n.At }

func (*Text) isNode()  {}
func (*Field) isNode() {}
func (*Not) isNode()   {}
func (*And) isNode()   {}
func (*Or) isNode()    {}
func (*Group) isNode() {}

// Error is a problem with the text of a query, at a place in it.
type Error struct {
	At  Span
	Msg string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s (character %d)", e.Msg, e.At.Start+1)
}
