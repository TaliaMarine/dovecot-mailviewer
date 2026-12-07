package query

import (
	"strings"
	"unicode/utf8"
)

// Parse reads the text of a query. Every problem it finds is an *Error that says where it is.
//
// The grammar, from the loosest operator to the tightest:
//
//	query  := expr
//	expr   := term { ( "AND" | <nothing> ) term }      AND binds looser than OR
//	term   := operand { "OR" operand }                 OR binds tighter than AND
//	operand:= "-" operand | "(" expr ")" | phrase | field | word
//
// AND and OR must be upper case, so `or` is an ordinary word. A field is a name, a colon, and a value that is a word,
// a quoted phrase, or nothing at all (which is an error).
func Parse(src string) (Query, error) {
	for i, r := range src {
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(src[i:]); size == 1 {
				return Query{}, &Error{At: Span{i, i + 1}, Msg: "the query is not valid text"}
			}
		}
	}
	toks, err := lex(src)
	if err != nil {
		return Query{}, err
	}
	if len(toks) == 0 {
		return Query{}, &Error{At: Span{0, 0}, Msg: "the query is empty"}
	}
	p := &parser{toks: toks, src: src}
	root, err := p.expr(0)
	if err != nil {
		return Query{}, err
	}
	if t := p.peek(); t.kind != tEOF {
		if t.kind == tRParen {
			return Query{}, &Error{At: t.at, Msg: "there is a ')' with no '(' before it"}
		}
		return Query{}, &Error{At: t.at, Msg: "unexpected " + t.describe()}
	}
	return Query{V: Version, Root: root}, nil
}

type kind int

const (
	tEOF kind = iota
	tLParen
	tRParen
	tMinus
	tOr
	tAnd
	tText  // a word or a phrase
	tField // name:value
)

type token struct {
	kind   kind
	value  string // the word, the phrase, or the field value
	name   string // a field's name, in lower case
	quoted bool
	at     Span
}

func (t token) describe() string {
	switch t.kind {
	case tLParen:
		return "'('"
	case tRParen:
		return "')'"
	case tMinus:
		return "'-'"
	case tOr:
		return "'OR'"
	case tAnd:
		return "'AND'"
	case tText:
		return "the word " + quoteIfNeeded(t.value)
	case tField:
		return "the field " + t.name
	}
	return "the end of the query"
}

type parser struct {
	toks []token
	pos  int
	src  string
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		end := len(p.src)
		return token{kind: tEOF, at: Span{end, end}}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

// startsOperand reports whether a token can begin a term, which is what makes two terms next to each other an AND.
func startsOperand(t token) bool {
	switch t.kind {
	case tText, tField, tMinus, tLParen:
		return true
	}
	return false
}

// expr parses operands joined by AND (explicit or implicit), where an operand is a run of OR-joined terms. minBP
// is the binding power of the operator that called us: an operator that binds no tighter ends this level.
func (p *parser) expr(minBP int) (Node, error) {
	left, err := p.term(0)
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		explicit := t.kind == tAnd
		if !explicit && !startsOperand(t) {
			return left, nil
		}
		const andBP = 10
		if andBP <= minBP {
			return left, nil
		}
		if explicit {
			p.next()
		}
		right, err := p.expr(andBP)
		if err != nil {
			return nil, err
		}
		if a, ok := left.(*And); ok {
			a.Children = append(a.Children, right)
			a.At.End = right.Where().End
			continue
		}
		left = &And{Children: []Node{left, right}, At: Span{left.Where().Start, right.Where().End}}
	}
}

// term parses operands joined by OR.
func (p *parser) term(minBP int) (Node, error) {
	left, err := p.operand()
	if err != nil {
		return nil, err
	}
	const orBP = 20
	for p.peek().kind == tOr && orBP > minBP {
		p.next()
		right, err := p.term(orBP)
		if err != nil {
			return nil, err
		}
		if o, ok := left.(*Or); ok {
			o.Children = append(o.Children, right)
			o.At.End = right.Where().End
			continue
		}
		left = &Or{Children: []Node{left, right}, At: Span{left.Where().Start, right.Where().End}}
	}
	return left, nil
}

// operand parses one thing that can be negated, grouped, or stand alone.
func (p *parser) operand() (Node, error) {
	t := p.peek()
	switch t.kind {
	case tMinus:
		p.next()
		child, err := p.operand()
		if err != nil {
			return nil, err
		}
		return &Not{Child: child, At: Span{t.at.Start, child.Where().End}}, nil
	case tLParen:
		p.next()
		inner, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		closing := p.peek()
		if closing.kind != tRParen {
			return nil, &Error{At: t.at, Msg: "this '(' is never closed"}
		}
		p.next()
		return &Group{Child: inner, At: Span{t.at.Start, closing.at.End}}, nil
	case tText:
		p.next()
		return &Text{Value: t.value, Quoted: t.quoted, At: t.at}, nil
	case tField:
		p.next()
		return &Field{Name: t.name, Value: t.value, Quoted: t.quoted, At: t.at}, nil
	case tOr:
		return nil, &Error{At: t.at, Msg: "OR needs a term before it"}
	case tAnd:
		return nil, &Error{At: t.at, Msg: "AND needs a term before it"}
	case tRParen:
		return nil, &Error{At: t.at, Msg: "there is nothing between the parentheses, or a ')' with no '(' before it"}
	}
	// The query ends where a term was expected: after a minus, an OR or an AND.
	return nil, &Error{At: t.at, Msg: "a search term is missing at the end"}
}

// lex splits the text into tokens.
func lex(src string) ([]token, error) {
	var out []token
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			out = append(out, token{kind: tLParen, at: Span{i, i + 1}})
			i++
		case c == ')':
			out = append(out, token{kind: tRParen, at: Span{i, i + 1}})
			i++
		case c == '"':
			val, end, err := readPhrase(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, token{kind: tText, value: val, quoted: true, at: Span{i, end}})
			i = end
		case c == '-' && i+1 < len(src) && !isSpace(src[i+1]) && src[i+1] != ')':
			out = append(out, token{kind: tMinus, at: Span{i, i + 1}})
			i++
		default:
			tok, end, err := readWord(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, tok)
			i = end
		}
	}
	return out, nil
}

// readWord reads a bare word, or a field whose value is a bare word or a quoted phrase.
func readWord(src string, start int) (token, int, error) {
	end := start
	for end < len(src) && !isSpace(src[end]) && src[end] != '(' && src[end] != ')' && src[end] != '"' {
		end++
	}
	word := src[start:end]
	if word == "OR" {
		return token{kind: tOr, at: Span{start, end}}, end, nil
	}
	if word == "AND" {
		return token{kind: tAnd, at: Span{start, end}}, end, nil
	}
	if colon := strings.IndexByte(word, ':'); colon > 0 && isFieldName(word[:colon]) {
		name := strings.ToLower(word[:colon])
		value := word[colon+1:]
		if value == "" && end < len(src) && src[end] == '"' {
			val, phraseEnd, err := readPhrase(src, end)
			if err != nil {
				return token{}, 0, err
			}
			return token{kind: tField, name: name, value: val, quoted: true, at: Span{start, phraseEnd}}, phraseEnd, nil
		}
		if value == "" {
			return token{}, 0, &Error{At: Span{start, end}, Msg: "the field " + name + " needs a value after the colon"}
		}
		return token{kind: tField, name: name, value: value, at: Span{start, end}}, end, nil
	}
	return token{kind: tText, value: word, at: Span{start, end}}, end, nil
}

// readPhrase reads a double-quoted phrase that starts at src[start]. A backslash escapes the next character.
func readPhrase(src string, start int) (string, int, error) {
	var b strings.Builder
	i := start + 1
	for i < len(src) {
		switch src[i] {
		case '\\':
			if i+1 < len(src) {
				_, size := utf8.DecodeRuneInString(src[i+1:])
				b.WriteString(src[i+1 : i+1+size])
				i += 1 + size
				continue
			}
			i++
		case '"':
			return b.String(), i + 1, nil
		default:
			_, size := utf8.DecodeRuneInString(src[i:])
			b.WriteString(src[i : i+size])
			i += size
		}
	}
	return "", 0, &Error{At: Span{start, len(src)}, Msg: "this quotation mark is never closed"}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// isFieldName reports whether s can be a field name: a letter, then letters, digits or underscores.
func isFieldName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if i == 0 && !letter {
			return false
		}
		if !letter && !(c >= '0' && c <= '9') && c != '_' {
			return false
		}
	}
	return true
}
