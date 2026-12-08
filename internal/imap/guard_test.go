package imap

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The read-only guard (G-03, 04 §7). Franking reads mail, and nothing in the application may change a mailbox.
// These checks run on the source, so a change that would add a write fails the build before it can run.
//
// Rules:
//  1. Only this package, and the dev seeder, import the IMAP client. The seeder fills the dev Dovecot with test
//     mail; it is reachable only through `frk seed` and nothing in the server imports it.
//  2. In this package, every command sent through the client is on an allowlist of read commands.
//  3. Mailboxes are opened with EXAMINE (SelectOptions{ReadOnly: true}), never SELECT.
//  4. Every body fetch is BODY.PEEK, which does not set \Seen.

// allowedCommands are the client methods this package may call. Adding one is a deliberate act: it must be a read.
var allowedCommands = map[string]bool{
	"Login": true, "Close": true, "List": true, "Select": true, "UIDSort": true, "Fetch": true,
	"Status": true, "Capability": true, "Noop": true, "Unselect": true, "UIDSearch": true,
	// Caps sends nothing: it returns the capabilities the server announced at login.
	"Caps": true,
	// Idle waits for the server to report a change, and sends nothing else. The watch (watch.go) is the only user.
	"Idle": true,
}

// neverCommands are write commands. They are listed separately so the failure message is unmistakable.
var neverCommands = map[string]bool{
	"Append": true, "Store": true, "Copy": true, "Move": true, "Expunge": true, "UIDExpunge": true, "Create": true,
	"Delete": true, "Rename": true, "Subscribe": true, "Unsubscribe": true, "SetACL": true, "DeleteACL": true,
	"SetMetadata": true, "SetQuota": true, "Replace": true,
}

const clientImport = "github.com/emersion/go-imap"

func parse(t *testing.T, name, src string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f
}

func recv(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return recv(x.X) + "." + x.Sel.Name
	}
	return ""
}

// checkCommands enforces rule 2 and the never-list for calls on the client (the variable `c` or the field `s.c`).
func checkCommands(f *ast.File) (bad []string) {
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		name := sel.Sel.Name
		switch {
		case neverCommands[name]:
			bad = append(bad, "write command "+recv(sel)+"(): this application never changes a mailbox")
		case (recv(sel.X) == "c" || recv(sel.X) == "s.c") && !allowedCommands[name]:
			bad = append(bad, "command "+name+"() is not on the read-only allowlist")
		}
		return true
	})
	return
}

// checkSelect enforces rule 3.
func checkSelect(f *ast.File) (bad []string) {
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Select" {
			return true
		}
		if !compositeHasTrue(call.Args[1], "ReadOnly") {
			bad = append(bad, "Select must be given SelectOptions{ReadOnly: true} (EXAMINE)")
		}
		return true
	})
	return
}

// checkPeek enforces rule 4: every body or binary section request has Peek: true.
func checkPeek(f *ast.File) (bad []string) {
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		t, ok := cl.Type.(*ast.SelectorExpr)
		if !ok || (t.Sel.Name != "FetchItemBodySection" && t.Sel.Name != "FetchItemBinarySection") {
			return true
		}
		if !compositeHasTrue(cl, "Peek") {
			bad = append(bad, t.Sel.Name+" without Peek: true would mark messages \\Seen on the server")
		}
		return true
	})
	return
}

func compositeHasTrue(e ast.Expr, key string) bool {
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if k, ok := kv.Key.(*ast.Ident); ok && k.Name == key {
			if v, ok := kv.Value.(*ast.Ident); ok && v.Name == "true" {
				return true
			}
		}
	}
	return false
}

// ---- the real source ----------------------------------------------------------------------------

func repoRoot(t *testing.T) string {
	t.Helper()
	d, _ := os.Getwd()
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		d = filepath.Dir(d)
	}
	t.Fatal("go.mod not found")
	return ""
}

func goFiles(t *testing.T, root string, includeTests bool) map[string]*ast.File {
	t.Helper()
	out := map[string]*ast.File{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "web") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".go") && (includeTests || !strings.HasSuffix(p, "_test.go")) {
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			out[p] = f
		}
		return nil
	})
	return out
}

func imports(f *ast.File) (paths []string) {
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		paths = append(paths, p)
	}
	return
}

func TestOnlyTheReadPackageImportsTheIMAPClient(t *testing.T) {
	root := repoRoot(t)
	allowed := []string{"internal/imap/", "internal/seed/"}
	var offenders []string
	for p, f := range goFiles(t, root, true) {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		for _, im := range imports(f) {
			if !strings.HasPrefix(im, clientImport) {
				continue
			}
			ok := false
			for _, a := range allowed {
				ok = ok || strings.HasPrefix(rel, a)
			}
			if !ok {
				offenders = append(offenders, rel+" imports "+im)
			}
		}
	}
	sort.Strings(offenders)
	if len(offenders) > 0 {
		t.Fatalf("only internal/imap (read-only, guarded) and internal/seed (dev tooling) may use the IMAP client:\n  %s", strings.Join(offenders, "\n  "))
	}
}

func TestTheServerNeverImportsTheSeeder(t *testing.T) {
	root := repoRoot(t)
	var offenders []string
	for p, f := range goFiles(t, root, true) {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/seed/") || rel == "cmd/frk/seed.go" || strings.HasSuffix(rel, "_test.go") {
			continue // tests are not part of the binary, and may use the seeder's generator for realistic mail
		}
		for _, im := range imports(f) {
			if strings.HasSuffix(im, "/internal/seed") {
				offenders = append(offenders, rel)
			}
		}
	}
	if len(offenders) > 0 {
		t.Fatalf("code that can write to IMAP must stay out of the server; imported by: %v", offenders)
	}
}

func TestThisPackageIsReadOnly(t *testing.T) {
	root := filepath.Join(repoRoot(t), "internal", "imap")
	checked := 0
	for p := range goFiles(t, root, false) {
		src, _ := os.ReadFile(p)
		f := parse(t, p, string(src))
		checked++
		for _, rule := range []struct {
			name string
			fn   func(*ast.File) []string
		}{{"commands", checkCommands}, {"examine", checkSelect}, {"peek", checkPeek}} {
			for _, v := range rule.fn(f) {
				t.Errorf("%s [%s]: %s", filepath.Base(p), rule.name, v)
			}
		}
	}
	if checked < 3 {
		t.Fatalf("only %d source files checked: the guard is not looking at the package", checked)
	}
}

// The checks above are only worth anything if they can fail. These feed them code that breaks each rule.
func TestTheGuardCatchesViolations(t *testing.T) {
	cases := []struct {
		name, src string
		check     func(*ast.File) []string
		want      string
	}{
		{"store flags", `package x; func f(c C) { c.Store(nil, nil, nil) }`, checkCommands, "write command"},
		{"append", `package x; func f(c C) { c.Append("m", 1, nil) }`, checkCommands, "write command"},
		{"expunge", `package x; func f(s S) { s.c.Expunge() }`, checkCommands, "write command"},
		{"move", `package x; func f(c C) { c.Move(nil, "x") }`, checkCommands, "write command"},
		{"delete mailbox", `package x; func f(c C) { c.Delete("x") }`, checkCommands, "write command"},
		{"unlisted command", `package x; func f(c C) { c.Namespace() }`, checkCommands, "not on the read-only allowlist"},
		{"unlisted via field", `package x; func f(s S) { s.c.Enable() }`, checkCommands, "not on the read-only allowlist"},
		{"select for writing", `package x; func f(c C) { c.Select("INBOX", nil) }`, checkSelect, "EXAMINE"},
		{"select not read-only", `package x; func f(c C) { c.Select("INBOX", &imap.SelectOptions{ReadOnly: false}) }`, checkSelect, "EXAMINE"},
		{"select options omitted", `package x; func f(c C) { c.Select("INBOX", &imap.SelectOptions{}) }`, checkSelect, "EXAMINE"},
		{"body fetch without peek", `package x; var _ = &imap.FetchItemBodySection{}`, checkPeek, "Peek"},
		{"peek false", `package x; var _ = &imap.FetchItemBodySection{Peek: false}`, checkPeek, "Peek"},
		{"binary fetch without peek", `package x; var _ = &imap.FetchItemBinarySection{}`, checkPeek, "Peek"},
	}
	for _, tc := range cases {
		got := tc.check(parse(t, tc.name+".go", tc.src))
		if len(got) == 0 || !strings.Contains(strings.Join(got, ";"), tc.want) {
			t.Errorf("%s: the guard did not catch it (got %v)", tc.name, got)
		}
	}
	// And it must not cry wolf at what the package legitimately does.
	ok := `package x
func f(c C, s S) {
	c.Login("a", "b"); s.c.List("", "*", nil); s.c.UIDSort(nil); s.c.Fetch(nil, nil)
	c.Select("INBOX", &imap.SelectOptions{ReadOnly: true})
	_ = &imap.FetchItemBodySection{Peek: true}
}`
	for name, fn := range map[string]func(*ast.File) []string{"commands": checkCommands, "examine": checkSelect, "peek": checkPeek} {
		if got := fn(parse(t, "ok.go", ok)); len(got) != 0 {
			t.Errorf("%s: false positive on legitimate code: %v", name, got)
		}
	}
}
