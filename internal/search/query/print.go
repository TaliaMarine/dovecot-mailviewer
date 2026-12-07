package query

import "strings"

// String prints the query in its canonical form: single spaces, AND left implicit, a group wherever the tree has one,
// and quotes only where the text needs them. Parse(q.String()) gives back the same tree.
func (q Query) String() string {
	if q.Root == nil {
		return ""
	}
	var b strings.Builder
	printNode(&b, q.Root)
	return b.String()
}

func printNode(b *strings.Builder, n Node) {
	switch n := n.(type) {
	case *Text:
		if n.Quoted || needsQuotesAsText(n.Value) {
			b.WriteString(quote(n.Value))
		} else {
			b.WriteString(n.Value)
		}
	case *Field:
		b.WriteString(n.Name)
		b.WriteByte(':')
		if n.Quoted || needsQuotesAsValue(n.Value) {
			b.WriteString(quote(n.Value))
		} else {
			b.WriteString(n.Value)
		}
	case *Not:
		b.WriteByte('-')
		printNode(b, n.Child)
	case *And:
		for i, c := range n.Children {
			if i > 0 {
				b.WriteByte(' ')
			}
			printNode(b, c)
		}
	case *Or:
		for i, c := range n.Children {
			if i > 0 {
				b.WriteString(" OR ")
			}
			// An AND inside an OR cannot be written bare: OR binds tighter, so it needs its brackets.
			if _, isAnd := c.(*And); isAnd {
				b.WriteByte('(')
				printNode(b, c)
				b.WriteByte(')')
				continue
			}
			printNode(b, c)
		}
	case *Group:
		b.WriteByte('(')
		printNode(b, n.Child)
		b.WriteByte(')')
	}
}

// needsQuotesAsText reports whether a word, written bare, would read back as something else: as a field, a
// keyword, a negation, or as more than one word.
func needsQuotesAsText(s string) bool {
	// A lone "-" is a word; a "-" with anything after it is a negation.
	if s == "" || s == "OR" || s == "AND" || (strings.HasPrefix(s, "-") && len(s) > 1) {
		return true
	}
	if i := strings.IndexByte(s, ':'); i > 0 && isFieldName(s[:i]) {
		return true
	}
	return strings.ContainsAny(s, " \t\n\r()\"")
}

// needsQuotesAsValue reports whether a field's value must be quoted to read back whole.
func needsQuotesAsValue(s string) bool {
	return s == "" || strings.ContainsAny(s, " \t\n\r()\"")
}

// quote writes s as a double-quoted phrase, escaping what the reader would take as structure.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == '"' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// quoteIfNeeded is for messages: a word as the user would recognise it.
func quoteIfNeeded(s string) string {
	if needsQuotesAsText(s) {
		return quote(s)
	}
	return s
}
