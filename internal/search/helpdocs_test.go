package search

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The user guides in docs/help are the text of the in-app Help (web/src/help). Every search written in them is an example that a
// person will copy or press "Try it" on, so each one must be a query that the planner accepts, and each one that is there to show a
// mistake (a ```query-error block) must be refused.

// helpScope is a scope that knows the lenses the guides mention and treats the person's addresses as known, so that lens: and the
// follow-up terms compile the way they do for a real person.
func helpScope(t *testing.T) scope {
	t.Helper()
	lens := func(text string) query.Node {
		q, err := query.Parse(text)
		if err != nil {
			t.Fatalf("lens %q: %v", text, err)
		}
		return q.Root
	}
	return scope{
		lenses: map[string]query.Node{
			"vip":      lens("is:vip"),
			"work":     lens("from:@acme.example"),
			"invoices": lens("bundle:receipts has:pdf"),
		},
		self: func() ([]string, error) { return []string{"me@example.org"}, nil },
	}
}

// fence is one fenced code block of a guide.
type fence struct {
	tag   string
	start int // the line of the opening fence, from 1
	lines []string
}

var fenceOpen = regexp.MustCompile("^```([A-Za-z0-9_-]*)\\s*$")

// fencesOf reads the fenced code blocks of a Markdown text. An unclosed block is an error.
func fencesOf(text string) ([]fence, error) {
	var out []fence
	var cur *fence
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if cur == nil {
			if strings.HasPrefix(line, "```") {
				m := fenceOpen.FindStringSubmatch(line)
				if m == nil {
					return nil, fmt.Errorf("line %d: a code fence needs a plain tag (```query, ```text, ```json, ```bash)", i+1)
				}
				cur = &fence{tag: m[1], start: i + 1}
			}
			continue
		}
		if strings.TrimSpace(line) == "```" {
			out = append(out, *cur)
			cur = nil
			continue
		}
		cur.lines = append(cur.lines, line)
	}
	if cur != nil {
		return nil, fmt.Errorf("line %d: a code block is never closed", cur.start)
	}
	return out, nil
}

func helpFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "docs", "help", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no guides found in docs/help: %v", err)
	}
	return files
}

// planHelp parses and plans one example the way a search does.
func planHelp(text string, sc scope) error {
	q, err := query.Parse(text)
	if err != nil {
		return err
	}
	if len(text) > MaxQueryBytes {
		return fmt.Errorf("longer than %d characters", MaxQueryBytes)
	}
	_, _, err = whereOf(q.Root, time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), sc, viewOf(q.Root))
	return err
}

func TestHelpDocsExamplesCompile(t *testing.T) {
	sc := helpScope(t)
	examples := 0
	for _, file := range helpFiles(t) {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(file)
		fences, err := fencesOf(string(raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, f := range fences {
			switch f.tag {
			case "query":
				for i, line := range f.lines {
					if strings.TrimSpace(line) == "" {
						continue
					}
					examples++
					if err := planHelp(line, sc); err != nil {
						t.Errorf("%s:%d: the example %q does not compile: %v", name, f.start+1+i, line, err)
					}
				}
			case "query-error":
				for i, line := range f.lines {
					if strings.TrimSpace(line) == "" {
						continue
					}
					examples++
					if err := planHelp(line, sc); err == nil {
						t.Errorf("%s:%d: %q is shown as a mistake, but the planner accepts it", name, f.start+1+i, line)
					}
				}
			case "":
				t.Errorf("%s:%d: a code block needs a tag (query, query-error, text, json, bash)", name, f.start)
			}
		}
	}
	if examples < 100 {
		t.Errorf("only %d examples found in the guides: are they written as ```query blocks?", examples)
	}
}

var (
	titleLine   = regexp.MustCompile(`^# \S`)
	mdLink      = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	slugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
)

func TestHelpDocsAreShapedForTheApp(t *testing.T) {
	files := helpFiles(t)
	pages := map[string]bool{}
	for _, f := range files {
		pages[strings.TrimSuffix(filepath.Base(f), ".md")] = true
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(file)
		if !slugPattern.MatchString(strings.TrimSuffix(name, ".md")) {
			t.Errorf("%s: the file name becomes the page's address: use lower case letters, digits and dashes", name)
		}
		lines := strings.Split(string(raw), "\n")
		if !titleLine.MatchString(lines[0]) {
			t.Errorf("%s: the first line must be '# Title'", name)
		}
		// The first line after the title that has text is the summary, written as a quotation.
		summary := ""
		for _, l := range lines[1:] {
			if strings.TrimSpace(l) != "" {
				summary = l
				break
			}
		}
		if !strings.HasPrefix(summary, "> ") || len(strings.TrimSpace(summary)) < 12 {
			t.Errorf("%s: the title must be followed by '> a summary sentence'", name)
		}
		if strings.Count(string(raw), "\n## ") < 2 {
			t.Errorf("%s: a guide needs at least two ## sections", name)
		}
		for _, m := range mdLink.FindAllStringSubmatch(string(raw), -1) {
			href := m[1]
			switch {
			case strings.HasPrefix(href, "https://"), strings.HasPrefix(href, "http://"), strings.HasPrefix(href, "#"):
			case strings.HasSuffix(strings.SplitN(href, "#", 2)[0], ".md"):
				if page := strings.TrimSuffix(strings.SplitN(href, "#", 2)[0], ".md"); !pages[page] {
					t.Errorf("%s: the link %q points to a guide that does not exist", name, href)
				}
			default:
				t.Errorf("%s: the link %q is not allowed (use https://, a guide such as search.md, or #section)", name, href)
			}
		}
		if strings.Contains(string(raw), "<script") || strings.Contains(string(raw), "<iframe") {
			t.Errorf("%s: no raw HTML in the guides", name)
		}
	}
}
