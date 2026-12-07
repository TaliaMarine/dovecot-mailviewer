package query

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The canonical form of what people type. A query that is already canonical prints as itself.
func TestTheCanonicalFormOfQueries(t *testing.T) {
	cases := map[string]string{
		"invoice 4471":                      "invoice 4471",
		"invoice OR receipt":                "invoice OR receipt",
		"a AND b":                           "a b",
		"a b OR c":                          "a b OR c",
		"(a OR b) c":                        "(a OR b) c",
		"-(a OR b)":                         "-(a OR b)",
		"--x":                               "--x",
		"from:alice@acme.com":               "from:alice@acme.com",
		`subject:"budget review" -tag:done`: `subject:"budget review" -tag:done`,
		`"exact phrase" word*`:              `"exact phrase" word*`,
		`"invoice"`:                         `"invoice"`,
		`FROM:Alice`:                        `from:Alice`,
		`or`:                                `or`,
		`size:>5MB after:2025-03-01 before:2025-06-30`: `size:>5MB after:2025-03-01 before:2025-06-30`,
		`in:"Projects/Q4"`:            `in:"Projects/Q4"`,
		`subject:"a \"quoted\" word"`: `subject:"a \"quoted\" word"`,
		`10:30`:                       `10:30`,
		`a OR b OR c`:                 `a OR b OR c`,
		`(a b) (c OR d) -(e)`:         `(a b) (c OR d) -(e)`,
		`a    b	c`:                    `a b c`,
	}
	for in, want := range cases {
		q, err := Parse(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if q.V != Version {
			t.Errorf("%q: version %d", in, q.V)
		}
		if got := q.String(); got != want {
			t.Errorf("%q printed as %q, want %q", in, got, want)
		}
	}
}

// OR binds tighter than the implicit AND, and parentheses change that.
func TestOrBindsTighterThanAnd(t *testing.T) {
	q := mustParse(t, "a b OR c")
	and, ok := q.Root.(*And)
	if !ok || len(and.Children) != 2 {
		t.Fatalf("root is %T: want an AND of two", q.Root)
	}
	if _, ok := and.Children[1].(*Or); !ok {
		t.Fatalf("the second operand is %T: want the OR", and.Children[1])
	}

	q = mustParse(t, "(a b) OR c")
	or, ok := q.Root.(*Or)
	if !ok {
		t.Fatalf("root is %T: want the OR", q.Root)
	}
	if _, ok := or.Children[0].(*Group); !ok {
		t.Fatalf("the parenthesised part is %T: want a group", or.Children[0])
	}
}

func TestNegationBindsTightest(t *testing.T) {
	q := mustParse(t, "-a OR b")
	or, ok := q.Root.(*Or)
	if !ok {
		t.Fatalf("root is %T", q.Root)
	}
	if _, ok := or.Children[0].(*Not); !ok {
		t.Fatalf("the left side is %T: want the negation alone", or.Children[0])
	}
}

func TestAFieldValueIsKeptAsWritten(t *testing.T) {
	q := mustParse(t, `in:"Projects/Q4" subject:OR`)
	and := q.Root.(*And)
	in := and.Children[0].(*Field)
	if in.Name != "in" || in.Value != "Projects/Q4" || !in.Quoted {
		t.Errorf("%+v", in)
	}
	sub := and.Children[1].(*Field)
	if sub.Value != "OR" || sub.Quoted {
		t.Errorf("%+v", sub)
	}
}

// Every error says where it is, in characters from 1, so that the search box can underline it.
func TestErrorsPointAtTheProblem(t *testing.T) {
	cases := []struct {
		in   string
		char int
		msg  string
	}{
		{"", 1, "the query is empty"},
		{"   ", 1, "the query is empty"},
		{"from:", 1, "the field from needs a value"},
		{`"unclosed`, 1, "this quotation mark is never closed"},
		{"(a b", 1, "this '(' is never closed"},
		{"a)", 2, "there is a ')' with no '(' before it"},
		{"OR a", 1, "OR needs a term before it"},
		{"a AND", 6, "a search term is missing at the end"},
		{"a OR", 5, "a search term is missing at the end"},
		{"a OR ()", 7, "there is nothing between the parentheses"},
		{"x (y AND", 9, "a search term is missing at the end"},
	}
	for _, c := range cases {
		_, err := Parse(c.in)
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%q: got %v, want an *Error", c.in, err)
			continue
		}
		if e.At.Start+1 != c.char {
			t.Errorf("%q: points at character %d, want %d (%v)", c.in, e.At.Start+1, c.char, e)
		}
		if !strings.Contains(e.Msg, c.msg) {
			t.Errorf("%q: message %q, want %q", c.in, e.Msg, c.msg)
		}
	}
}

// Parse, print, parse again: the same tree, and the same text the second time. This is what lets a stored query be
// read back exactly as it was written.
func TestRoundTripIsTheIdentity(t *testing.T) {
	inputs := []string{
		"invoice 4471", "a b OR c", "(a OR b) (c d)", "-x -(y OR z)", `subject:"a \"b\" \\ c"`, `"ends with \\"`,
		"from:@acme.test size:>=2KB", "x:y:z", "10:30 -10:30", `""`, `"-leading"`, "a AND b AND c",
		"((((a))))", "a -b -c OR d e", "tag:a -tag:b (cat:x OR cat:y)", "ünïcode café", "a - b", "(-) -",
	}
	for _, in := range inputs {
		q1, err := Parse(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		s1 := q1.String()
		q2, err := Parse(s1)
		if err != nil {
			t.Errorf("%q printed as %q, which does not parse: %v", in, s1, err)
			continue
		}
		if !reflect.DeepEqual(strip(q1.Root), strip(q2.Root)) {
			t.Errorf("%q: the tree changed on the way through %q", in, s1)
		}
		if s2 := q2.String(); s2 != s1 {
			t.Errorf("%q: printing is not stable: %q then %q", in, s1, s2)
		}
	}
}

// FuzzParse: no input may panic, and every input that parses must survive the round trip.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"invoice 4471", `subject:"budget review" -tag:done`, "a b OR (c d)", `"unclosed`, "from:", "((", "-", "a:b:c",
		`\"`, "\x00\xff", "OR AND", "in:\"Projects/Q4\" size:>5MB",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		q1, err := Parse(in)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%q: a parse problem must be an *Error, got %T", in, err)
			}
			if e.At.Start < 0 || e.At.Start > len(in) {
				t.Fatalf("%q: error points outside the text: %v", in, e)
			}
			return
		}
		s1 := q1.String()
		q2, err := Parse(s1)
		if err != nil {
			t.Fatalf("%q printed as %q, which does not parse: %v", in, s1, err)
		}
		if !reflect.DeepEqual(strip(q1.Root), strip(q2.Root)) {
			t.Fatalf("%q: the tree changed on the way through %q", in, s1)
		}
	})
}

func mustParse(t *testing.T, s string) Query {
	t.Helper()
	q, err := Parse(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return q
}

// strip returns the tree with its positions cleared, so that two parses of different text compare by shape.
func strip(n Node) Node {
	switch n := n.(type) {
	case *Text:
		return &Text{Value: n.Value, Quoted: n.Quoted}
	case *Field:
		return &Field{Name: n.Name, Value: n.Value, Quoted: n.Quoted}
	case *Not:
		return &Not{Child: strip(n.Child)}
	case *Group:
		return &Group{Child: strip(n.Child)}
	case *And:
		out := &And{}
		for _, c := range n.Children {
			out.Children = append(out.Children, strip(c))
		}
		return out
	case *Or:
		out := &Or{}
		for _, c := range n.Children {
			out.Children = append(out.Children, strip(c))
		}
		return out
	}
	return nil
}
