package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/eval"
)

func (f *fixture) runEval(set eval.File) eval.Report {
	f.t.Helper()
	pool, err := f.users.For(f.t.Context(), f.uid)
	if err != nil {
		f.t.Fatal(err)
	}
	r, err := eval.Run(f.t.Context(), &search.Service{Users: f.users}, eval.PoolKeys(pool), f.uid, set)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// The gate measures what the bar says: the wanted message in the top 10, for 90% of at least 30 questions.
func TestTheQualityGateMeasuresRecallAtTen(t *testing.T) {
	f := newFixture(t, 50)
	words := []string{"zebrafish", "marmalade", "quincunx", "ocelot", "tamarind"}
	var set eval.File
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("q%d@example.test", i)
		f.srv.add("INBOX", id, fmt.Sprintf("Topic %d about %s%d", i, words[i%len(words)], i))
		set.Questions = append(set.Questions, eval.Question{
			ID: fmt.Sprintf("q%d", i), Question: "a question", Query: fmt.Sprintf("%s%d", words[i%len(words)], i),
			Expect: []string{"mid:" + id}, Filters: i%10 == 0,
		})
	}
	f.sync("INBOX")

	r := f.runEval(set)
	if r.Passed != 30 || r.Recall != 1 || !r.Enough || !r.Pass {
		t.Fatalf("every question has its message first: %+v", r)
	}
	if r.FiltersShare < 0.09 || r.FiltersShare > 0.11 {
		t.Fatalf("3 of 30 questions needed filters: %v", r.FiltersShare)
	}
	if r.Results[4].Rank != 1 {
		t.Fatalf("rank: %+v", r.Results[4])
	}

	// Three questions whose message cannot be found drop it to 90%: still a pass. A fourth makes it fail.
	for i := 0; i < 3; i++ {
		set.Questions[i].Expect = []string{"mid:not-in-the-archive@example.test"}
	}
	if r := f.runEval(set); r.Passed != 27 || !r.Pass {
		t.Fatalf("90%% passes: %+v", r)
	}
	set.Questions[3].Expect = []string{"mid:not-in-the-archive@example.test"}
	r = f.runEval(set)
	if r.Passed != 26 || r.Pass {
		t.Fatalf("below 90%% fails: %+v", r)
	}
	text := r.String()
	for _, want := range []string{"MISS  q0", "not in the first 50 results", "recall@10", "FAIL"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report must say %q:\n%s", want, text)
		}
	}
}

// A message that is found, but not within the first ten, is a miss that says where it was.
func TestAMessageBeyondTheTopTenIsAMiss(t *testing.T) {
	f := newFixture(t, 50)
	for i := 0; i < 15; i++ {
		f.srv.add("INBOX", fmt.Sprintf("m%d@example.test", i), "Weekly report")
	}
	f.sync("INBOX")
	// All fifteen match equally; the newest come first, so the oldest is far down.
	var oldest string
	if err := f.pool.QueryRow(f.t.Context(), "select stable_key from contents order by received_at asc, id asc limit 1").Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	r := f.runEval(eval.File{Questions: []eval.Question{{ID: "old", Query: "weekly report", Expect: []string{oldest}}}})
	if r.Results[0].Rank <= eval.TopN || r.Results[0].Pass || r.Passed != 0 {
		t.Fatalf("%+v", r.Results[0])
	}
	if !strings.Contains(r.String(), "not in the top 10") {
		t.Fatalf("%s", r.String())
	}
	if r.Pass || r.Enough {
		t.Fatalf("one question cannot pass the gate: %+v", r)
	}
}

func TestAQuestionFileIsCheckedWithAllItsProblemsAtOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "q.yaml")
	bad := `questions:
  - id: a
    query: "from:alice"
    expect: ["mid:x@y"]
  - id: a
    query: 'from:"unterminated'
    expect: ["not-a-key"]
  - query: ""
`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := eval.Load(path)
	if err == nil {
		t.Fatal("a broken file must be refused")
	}
	for _, want := range []string{"the id is used twice", "does not parse", "is not a stable key", "has no id", "has no query", "names no expected message"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	// The example that ships with the repository is a valid file.
	if _, err := eval.Load(filepath.Join("..", "..", "testdata", "eval", "search", "example.yaml")); err != nil {
		t.Fatalf("example.yaml: %v", err)
	}
	// A misspelt key is refused rather than ignored.
	if err := os.WriteFile(path, []byte("questions:\n  - id: a\n    qeury: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := eval.Load(path); err == nil {
		t.Fatal("an unknown field must be refused")
	}
}

// Stable keys are lower case, and a Message-ID copied from a header is not: either finds the message.
func TestExpectedKeysAreComparedWithoutCase(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "CaMeL.Case@Example.TEST", "Weekly report")
	f.sync("INBOX")
	r := f.runEval(eval.File{Questions: []eval.Question{{ID: "x", Query: "weekly report", Expect: []string{"mid:CaMeL.Case@Example.TEST"}}}})
	if r.Passed != 1 || r.Results[0].Rank != 1 {
		t.Fatalf("%+v", r.Results[0])
	}
}

// "Why is this not found?" is answered from the index itself: the state, the attachments with their notes, the lengths of
// the text, and which vectors have each word.
func TestWhyExplainsHowAMessageIsIndexed(t *testing.T) {
	f := newFixture(t, 10)
	doc := zipBytes(t, map[string]string{"word/document.xml": wordXML})
	f.addWithAttachments("why1@example.test", "Papers", "see attached", att{"quote.docx", "application/octet-stream", doc}, att{"photo.jpg", "image/jpeg", []byte{1, 2, 3}})
	f.sync("INBOX")
	pool, err := f.users.For(f.t.Context(), f.uid)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := eval.Why(f.t.Context(), &out, pool, "MID:Why1@Example.test", "zebrafish nonexistentword"); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{`"Papers"`, "state text", `"quote.docx"`, `"photo.jpg"`, "too small to hold text", `word "zebrafish": english true`, `word "nonexistentword": english false`} {
		if !strings.Contains(got, want) {
			t.Errorf("the explanation lacks %q:\n%s", want, got)
		}
	}
	if err := eval.Why(f.t.Context(), &out, pool, "mid:nobody@example.test", ""); err == nil {
		t.Error("a message that is not in the index must say so")
	}
}
