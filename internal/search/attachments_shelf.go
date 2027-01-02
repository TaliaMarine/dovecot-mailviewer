package search

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The terms the attachment shelf adds to the language (docs/spec/06 §7): ext:pdf, mime:image/*, att:>3. The shelf itself is in shelf.go.

// attCond is the condition, on an attachment (aliased at), that one of the language's attachment terms says. ok is false for a term
// that is not about the file itself.
func (c *compiler) attCond(n *query.Field) (cond string, ok bool, err error) {
	v := strings.ToLower(strings.TrimSpace(n.Value))
	switch n.Name {
	case "ext":
		ext := strings.TrimPrefix(v, ".")
		if ext == "" || len(ext) > 10 || strings.Trim(ext, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
			return "", true, &query.Error{At: n.At, Msg: "ext: write a file extension such as pdf or docx"}
		}
		return fmt.Sprintf("lower(at.filename) like %s", c.arg("%."+ext)), true, nil
	case "mime":
		if v == "" || len(v) > 100 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789.+*/-") != "" || !strings.Contains(v, "/") {
			return "", true, &query.Error{At: n.At, Msg: "mime: write a type such as application/pdf or image/*"}
		}
		return fmt.Sprintf("lower(at.mime) like %s", c.arg(strings.ReplaceAll(escapeLike(v), "*", "%"))), true, nil
	case "filename":
		return fmt.Sprintf("at.filename ilike %s", c.arg(globToLike(n.Value))), true, nil
	case "has":
		if cond, ok := attachmentKinds[v]; ok {
			return cond, true, nil
		}
	case "attachment":
		cond, err := c.attachmentTextCond(n)
		return cond, true, err
	}
	return "", false, nil
}

// attCount is att:>3: how many attachments the message has. Only attachments the text pass has listed are counted.
func (c *compiler) attCount(n *query.Field) (string, error) {
	op, rest := "=", strings.TrimSpace(n.Value)
	for _, o := range []string{">=", "<=", ">", "<", "="} {
		if strings.HasPrefix(rest, o) {
			op, rest = o, rest[len(o):]
			break
		}
	}
	count, err := strconv.Atoi(rest)
	if err != nil || count < 0 || count > 1000 {
		return "", &query.Error{At: n.At, Msg: "att: write a count such as att:>3, att:>=2 or att:0"}
	}
	return fmt.Sprintf("(select count(*) from attachments at where at.content_id = c.id) %s %s", op, c.arg(int64(count))), nil
}

// shelfField compiles ext:, mime: and att: (the terms the shelf adds), as conditions on the message.
func (c *compiler) shelfField(n *query.Field) (string, error) {
	if n.Name == "att" {
		return c.attCount(n)
	}
	cond, _, err := c.attCond(n)
	if err != nil {
		return "", err
	}
	return "exists (select 1 from attachments at where at.content_id = c.id and " + cond + ")", nil
}

// rowTerms are the conditions, on an attachment, that the query's own top-level terms about files (ext:, mime:, filename:, has:pdf, attachment:word)
// put on the rows of the shelf: a shelf asked for ext:pdf lists the PDFs, not every file of the messages that carried one.
func (c *compiler) rowTerms(root query.Node) ([]string, error) {
	if root == nil {
		return nil, nil
	}
	terms := []query.Node{root}
	if and, ok := root.(*query.And); ok {
		terms = and.Children
	}
	var out []string
	for _, t := range terms {
		neg := false
		if not, ok := t.(*query.Not); ok {
			neg, t = true, not.Child
		}
		f, ok := t.(*query.Field)
		if !ok {
			continue
		}
		cond, ok, err := c.attCond(f)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if neg {
			cond = "not (" + cond + ")"
		}
		out = append(out, cond)
	}
	return out, nil
}
