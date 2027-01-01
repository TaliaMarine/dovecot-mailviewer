package syncer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// exporter is an Exports that writes in the test's temporary directory and runs each job at once.
func (f *fixture) exporter(max int) *Exports {
	f.t.Helper()
	e := &Exports{Sy: f.sy, Dir: f.t.TempDir(), Max: max}
	e.Enqueue = func(ctx context.Context, userID, id int64) error { return e.Run(ctx, userID, id) }
	if err := e.Open(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(e.Close)
	return e
}

func (f *fixture) export(e *Exports, sel search.Selection, format string) ExportInfo {
	f.t.Helper()
	x, err := e.Create(context.Background(), f.uid, sel, format)
	if err != nil {
		f.t.Fatalf("create: %v", err)
	}
	return x
}

func (f *fixture) download(e *Exports, id int64) []byte {
	f.t.Helper()
	rc, _, err := e.Download(context.Background(), f.uid, id)
	if err != nil {
		f.t.Fatalf("download: %v", err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func rawFor(id, subject, body string) string {
	return "From: Sender <sender@example.test>\r\nTo: alice@example.test\r\nSubject: " + subject + "\r\nMessage-ID: <" + id + ">\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func TestAZipOfEMLHoldsEachMessageByteForByte(t *testing.T) {
	f := newFixture(t, 10)
	raws := map[string]string{}
	for i, subj := range []string{"Invoice one", "Invoice two", "Invoice two", "Lunch"} {
		id := fmt.Sprintf("z%d@example.test", i)
		f.srv.add("INBOX", id, subj)
		raws[id] = rawFor(id, subj, fmt.Sprintf("body number %d\r\nwith accents é and a trailing space \r\n", i))
		f.srv.setBody(id, raws[id])
	}
	f.sync("INBOX")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "invoice"}, "eml-zip")
	if x.State != "done" || x.Total != 3 || x.Done != 3 || x.Missing != 0 || !strings.HasSuffix(x.Filename, ".zip") || x.Size == 0 {
		t.Fatalf("%+v", x)
	}
	zr, err := zip.NewReader(bytes.NewReader(f.download(e, x.ID)), x.Size)
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("%d files", len(zr.File))
	}
	names := map[string]bool{}
	for _, zf := range zr.File {
		if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_sender_example.test_Invoice_(one|two)(-2)?\.eml$`).MatchString(zf.Name) || names[zf.Name] {
			t.Errorf("a safe, dated, unique name: %q", zf.Name)
		}
		names[zf.Name] = true
		rc, _ := zf.Open()
		got, _ := io.ReadAll(rc)
		rc.Close()
		ok := false
		for _, raw := range raws {
			if string(got) == raw {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s is not byte for byte one of the messages:\n%q", zf.Name, got)
		}
	}
}

// mboxrd quotes any line that starts with From, or with > and then From, with one more >: reading takes exactly one off.
func TestAnMboxQuotesFromLinesAndReadsBackExactly(t *testing.T) {
	f := newFixture(t, 10)
	body := "From the desk of the manager\r\n>From a quote\r\n>>From a quote of a quote\r\nnot From at the start\r\n"
	var all []string
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("m%d@example.test", i)
		f.srv.add("INBOX", id, fmt.Sprintf("Mail %d", i))
		raw := rawFor(id, fmt.Sprintf("Mail %d", i), body)
		f.srv.setBody(id, raw)
		all = append(all, raw)
	}
	f.sync("INBOX")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "mail"}, "mbox")
	if x.State != "done" || x.Done != 2 {
		t.Fatalf("%+v", x)
	}
	got := string(f.download(e, x.ID))
	if strings.Count(got, "\nFrom sender@example.test ")+boolToInt(strings.HasPrefix(got, "From sender@example.test ")) != 2 {
		t.Fatalf("one From line for each message:\n%s", got)
	}
	for _, line := range []string{">From the desk of the manager", ">>From a quote\r", ">>>From a quote of a quote\r"} {
		if !strings.Contains(got, line) {
			t.Errorf("missing the quoted line %q", line)
		}
	}
	// Read it back: split at the From lines, take one > off each quoted line, and the messages are what they were.
	parts := regexp.MustCompile(`(?m)^From sender@example\.test [^\n]*\n`).Split(got, -1)[1:]
	if len(parts) != 2 {
		t.Fatalf("%d messages read back", len(parts))
	}
	for i, p := range parts {
		p = strings.TrimSuffix(p, "\n") // the blank line that ends each message
		p = regexp.MustCompile(`(?m)^>(>*From )`).ReplaceAllString(p, "$1")
		if p != all[i] {
			t.Errorf("message %d does not read back as it was:\n%q\n%q", i, p, all[i])
		}
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestCSVAndJSONCarryTheMetadataAndTheTags(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "c1@example.test", "=HYPERLINK(\"http://evil.example\")")
	f.srv.add("INBOX", "c2@example.test", "Quarterly, \"quoted\" numbers")
	f.sync("INBOX")
	f.tag("2026 Taxes")
	f.apply(f.stage(search.Selection{IDs: []int64{f.idOf("Quarterly, \"quoted\" numbers")}}, search.TagAdd, "2026 Taxes").ID)
	e := f.exporter(100)

	x := f.export(e, search.Selection{Query: "in:INBOX"}, "csv")
	rows, err := csv.NewReader(bytes.NewReader(f.download(e, x.ID))).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	if rows[0][0] != "id" || rows[0][10] != "tags" {
		t.Fatalf("header: %v", rows[0])
	}
	var tagged, formula []string
	for _, r := range rows[1:] {
		if strings.Contains(r[6], "Quarterly") {
			tagged = r
		} else {
			formula = r
		}
	}
	if tagged[6] != `Quarterly, "quoted" numbers` || tagged[10] != "2026 Taxes" || tagged[7] != "INBOX" || tagged[9] != "c2@example.test" {
		t.Fatalf("a row: %v", tagged)
	}
	if !strings.HasPrefix(formula[6], "'=") {
		t.Fatalf("a subject that is a formula must not run as one in a spreadsheet: %q", formula[6])
	}

	x = f.export(e, search.Selection{Query: "in:INBOX"}, "json")
	var objs []map[string]any
	if err := json.Unmarshal(f.download(e, x.ID), &objs); err != nil || len(objs) != 2 {
		t.Fatalf("%d objects, %v", len(objs), err)
	}
	for _, o := range objs {
		if o["subject"] == `Quarterly, "quoted" numbers` {
			if tags, _ := o["tags"].([]any); len(tags) != 1 || tags[0] != "2026 Taxes" {
				t.Fatalf("%v", o)
			}
		}
	}
}

func TestAMessageTheServerNoLongerHasIsCountedNotFatal(t *testing.T) {
	f := newFixture(t, 10)
	var gone uint32
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("g%d@example.test", i)
		uid := f.srv.add("INBOX", id, fmt.Sprintf("Quote %d", i))
		f.srv.setBody(id, rawFor(id, fmt.Sprintf("Quote %d", i), "x"))
		if i == 1 {
			gone = uid
		}
	}
	f.sync("INBOX")
	f.srv.expunge("INBOX", gone) // gone from the server, not yet noticed by the index
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "quote"}, "eml-zip")
	if x.State != "done" || x.Done != 2 || x.Missing != 1 || x.Total != 3 {
		t.Fatalf("%+v", x)
	}
}

func TestAnExportHasLimitsAndAScope(t *testing.T) {
	f := newFixture(t, 10)
	for i := 0; i < 3; i++ {
		f.srv.add("INBOX", fmt.Sprintf("l%d@example.test", i), fmt.Sprintf("Limit %d", i))
	}
	f.sync("INBOX")
	e := f.exporter(2)
	ctx := context.Background()
	if _, err := e.Create(ctx, f.uid, search.Selection{Query: "limit"}, "csv"); !errors.Is(err, ErrExportTooLarge) {
		t.Errorf("more than the limit: %v", err)
	}
	if _, err := e.Create(ctx, f.uid, search.Selection{Query: "nothing-matches-this"}, "csv"); !errors.Is(err, ErrExportEmpty) {
		t.Errorf("nothing selected: %v", err)
	}
	if _, err := e.Create(ctx, f.uid, search.Selection{Query: "limit"}, "docx"); !errors.Is(err, ErrExportFormat) {
		t.Errorf("a format that is not written: %v", err)
	}
	// There is no whole-mailbox export: an empty selection is refused, as it is for bulk actions.
	if _, err := e.Create(ctx, f.uid, search.Selection{}, "csv"); !errors.Is(err, search.ErrSelection) {
		t.Errorf("no scope: %v", err)
	}
	if _, err := e.Create(ctx, f.uid, search.Selection{Query: "limit", IDs: []int64{1}}, "csv"); !errors.Is(err, search.ErrSelection) {
		t.Errorf("a query and ids together: %v", err)
	}
}

func TestExportsExpireAndAreDeleted(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "e1@example.test", "Expiry")
	f.sync("INBOX")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "expiry"}, "csv")
	dir := filepath.Join(e.Dir, userDir(f.uid))
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatalf("the file is in the person's folder: %v", files)
	}
	if _, err := f.pool.Exec(context.Background(), "update exports set expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.OpenFile(context.Background(), f.uid, x.ID); !errors.Is(err, ErrExportExpired) {
		t.Fatalf("an expired export is not served: %v", err)
	}
	// The next listing sweeps it away, row and file.
	list, err := e.List(context.Background(), f.uid, 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("the file is removed with it: %v", files)
	}
	y := f.export(e, search.Selection{Query: "expiry"}, "csv")
	if err := e.Delete(context.Background(), f.uid, y.ID); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("%v", files)
	}
	if _, err := e.Get(context.Background(), f.uid, y.ID); !errors.Is(err, ErrExportNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestAnExportOfATagIsScopedToIt(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "t1@example.test", "Alpha")
	f.srv.add("INBOX", "t2@example.test", "Beta")
	f.srv.add("INBOX", "t3@example.test", "Gamma")
	f.sync("INBOX")
	f.tag("Keep")
	f.apply(f.stage(search.Selection{IDs: []int64{f.idOf("Alpha"), f.idOf("Gamma")}}, search.TagAdd, "Keep").ID)
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "tag:keep", ExcludeIDs: []int64{f.idOf("Gamma")}}, "json")
	var objs []map[string]any
	if err := json.Unmarshal(f.download(e, x.ID), &objs); err != nil || len(objs) != 1 || objs[0]["subject"] != "Alpha" {
		t.Fatalf("%v %v", objs, err)
	}
}
