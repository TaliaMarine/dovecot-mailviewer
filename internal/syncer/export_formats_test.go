package syncer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

// ---- helpers -------------------------------------------------------------------------------------------------------------

type testAtt struct {
	name, ctype, cid string
	data             []byte
}

// rawWith is a multipart message with a text body and some attachments.
func rawWith(id, subject, body string, atts ...testAtt) string {
	var b strings.Builder
	b.WriteString("From: Sender <sender@example.test>\r\nTo: alice@example.test\r\nSubject: " + subject + "\r\nMessage-ID: <" + id + ">\r\nMIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/mixed; boundary=\"BOUND\"\r\n\r\n")
	b.WriteString("--BOUND\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n")
	for _, a := range atts {
		if a.cid != "" { // the picture is shown by the message's HTML
			b.WriteString("--BOUND\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p><img src=\"cid:" + a.cid + "\"></p>\r\n")
		}
		b.WriteString("--BOUND\r\nContent-Type: " + a.ctype + "; name=\"" + a.name + "\"\r\n")
		disp := "attachment"
		if a.cid != "" {
			disp = "inline"
			b.WriteString("Content-ID: <" + a.cid + ">\r\n")
		}
		b.WriteString("Content-Disposition: " + disp + "; filename=\"" + a.name + "\"\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		enc := base64.StdEncoding.EncodeToString(a.data)
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	b.WriteString("--BOUND--\r\n")
	return b.String()
}

func zipEntries(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[zf.Name] = b
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func heapAfterGC() uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// ---- XLSX ----------------------------------------------------------------------------------------------------------------

type xlsxCell struct {
	R    string `xml:"r,attr"`
	T    string `xml:"t,attr"`
	V    string `xml:"v"`
	Text string `xml:"is>t"`
}

type xlsxSheet struct {
	Rows []struct {
		R     int        `xml:"r,attr"`
		Cells []xlsxCell `xml:"c"`
	} `xml:"sheetData>row"`
	Filter struct {
		Ref string `xml:"ref,attr"`
	} `xml:"autoFilter"`
}

func readSheet(t *testing.T, data []byte) xlsxSheet {
	t.Helper()
	parts := zipEntries(t, data)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml"} {
		if _, ok := parts[name]; !ok {
			t.Fatalf("the workbook has no %s", name)
		}
		if err := xml.Unmarshal(parts[name], new(struct{})); err != nil {
			t.Fatalf("%s is not well-formed: %v", name, err)
		}
	}
	var sh xlsxSheet
	if err := xml.Unmarshal(parts["xl/worksheets/sheet1.xml"], &sh); err != nil {
		t.Fatal(err)
	}
	return sh
}

func TestXLSXHasTheColumnsOfTheCSVAndStopsFormulas(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "x1@example.test", "=HYPERLINK(\"http://evil.example\")")
	f.srv.add("INBOX", "x2@example.test", "Quarterly <numbers> & \"more\"\x01")
	f.sync("INBOX")
	f.tag("2026 Taxes")
	f.apply(f.stage(search.Selection{IDs: []int64{f.idOf("Quarterly <numbers> & \"more\"\x01")}}, search.TagAdd, "2026 Taxes").ID)
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "in:INBOX"}, "xlsx")
	if x.State != "done" || x.Done != 2 || !strings.HasSuffix(x.Filename, ".xlsx") {
		t.Fatalf("%+v", x)
	}
	sh := readSheet(t, f.download(e, x.ID))
	if len(sh.Rows) != 3 || sh.Filter.Ref != "A1:K3" {
		t.Fatalf("%d rows, filter %q", len(sh.Rows), sh.Filter.Ref)
	}
	var header []string
	for _, c := range sh.Rows[0].Cells {
		header = append(header, c.Text)
	}
	if strings.Join(header, ",") != strings.Join(metaHeader, ",") {
		t.Fatalf("the columns are the CSV's: %v", header)
	}
	byCol := func(row int) map[string]xlsxCell {
		m := map[string]xlsxCell{}
		for _, c := range sh.Rows[row].Cells {
			m[strings.TrimRight(c.R, "0123456789")] = c
		}
		return m
	}
	sawFormula, sawTagged := false, false
	for i := 1; i < 3; i++ {
		c := byCol(i)
		if c["A"].V == "" || c["A"].T != "" || c["I"].V == "" {
			t.Errorf("id and size are numbers: %+v", c)
		}
		switch {
		case strings.HasPrefix(c["G"].Text, "'="):
			sawFormula = true // the subject that is a formula is quoted and is text
			if c["G"].T != "inlineStr" {
				t.Errorf("a formula must be text: %+v", c["G"])
			}
		case strings.HasPrefix(c["G"].Text, "Quarterly <numbers> & \"more\""):
			sawTagged = c["K"].Text == "2026 Taxes" && c["H"].Text == "INBOX" && c["J"].Text == "x2@example.test"
		}
	}
	if !sawFormula || !sawTagged {
		t.Fatalf("formula %v tagged %v", sawFormula, sawTagged)
	}
}

// The spreadsheet is written row by row into the zip, so memory does not grow with the rows (EXP-6).
func TestXLSXOf50000RowsDoesNotGrowTheHeap(t *testing.T) {
	var out countWriter
	x, err := newXLSX(&out)
	if err != nil {
		t.Fatal(err)
	}
	base := heapAfterGC()
	var peak uint64
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 50_000; i++ {
		r := exportRow{ID: int64(i), ReceivedAt: now, Subject: fmt.Sprintf("Subject number %d with some length to it", i), FromName: "Sender Name", FromAddr: "sender@example.test",
			To: []string{"alice@example.test", "bob@example.test"}, Mailbox: "INBOX", SizeBytes: 12345, MessageID: fmt.Sprintf("id%d@example.test", i), Tags: []string{"a", "b"}}
		if err := x.add(r, nil); err != nil {
			t.Fatal(err)
		}
		if i%10_000 == 0 {
			peak = max(peak, heapAfterGC())
		}
	}
	if err := x.close(); err != nil {
		t.Fatal(err)
	}
	grown := int64(peak) - int64(base)
	t.Logf("50,000 rows: %.1f MB written, heap grew by %.1f MB", float64(out.n)/1e6, float64(grown)/1e6)
	if grown > 100<<20 {
		t.Fatalf("the heap grew by %d MB", grown>>20)
	}
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// ---- Maildir -------------------------------------------------------------------------------------------------------------

func TestAMaildirZipKeepsFoldersFlagsAndBytes(t *testing.T) {
	f := newFixture(t, 10)
	add := func(folder, id, subject string, flags ...string) string {
		f.srv.add(folder, id, subject, flags...)
		raw := rawFor(id, subject, "body of "+subject+"\r\nFrom the desk\r\n")
		f.srv.setBody(id, raw)
		return raw
	}
	raws := map[string]string{
		"read":    add("INBOX", "d1@example.test", "Mdir read", `\Seen`),
		"unread":  add("INBOX", "d2@example.test", "Mdir unread"),
		"all":     add("INBOX", "d3@example.test", "Mdir flagged", `\Seen`, `\Flagged`, `\Answered`, `\Draft`),
		"archive": add("Archive/2024", "d4@example.test", "Mdir archive", `\Seen`),
		"odd":     add("cur", "d5@example.test", "Mdir odd folder", `\Deleted`),
	}
	f.sync("INBOX")
	f.sync("Archive/2024")
	f.sync("cur")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "mdir"}, "maildir-zip")
	if x.State != "done" || x.Done != 5 || x.Missing != 0 || !strings.HasSuffix(x.Filename, ".zip") {
		t.Fatalf("%+v", x)
	}
	files := zipEntries(t, f.download(e, x.ID))
	for _, d := range []string{"INBOX/cur/", "INBOX/new/", "INBOX/tmp/", "Archive/2024/cur/", "Archive/2024/new/", "Archive/2024/tmp/", "_cur/cur/", "_cur/new/", "_cur/tmp/"} {
		if _, ok := files[d]; !ok {
			t.Errorf("no directory %s in %v", d, sortedKeys(files))
		}
	}
	find := func(re string) (string, string) {
		var hit []string
		for name := range files {
			if regexp.MustCompile(re).MatchString(name) {
				hit = append(hit, name)
			}
		}
		if len(hit) != 1 {
			t.Fatalf("%s matches %v (of %v)", re, hit, sortedKeys(files))
		}
		return hit[0], string(files[hit[0]])
	}
	check := func(re, want string) {
		t.Helper()
		name, got := find(re)
		if got != want {
			t.Errorf("%s is not byte for byte the message:\n%q\n%q", name, got, want)
		}
	}
	check(`^INBOX/cur/\d+\.M\d+\.franking:2,S$`, raws["read"])
	check(`^INBOX/new/\d+\.M\d+\.franking$`, raws["unread"]) // unread and no other flag: new, with no info
	check(`^INBOX/cur/\d+\.M\d+\.franking:2,DFRS$`, raws["all"])
	check(`^Archive/2024/cur/\d+\.M\d+\.franking:2,S$`, raws["archive"])
	check(`^_cur/cur/\d+\.M\d+\.franking:2,T$`, raws["odd"]) // a folder called "cur" cannot be a Maildir's own cur
}

func TestMaildirFlagLettersAreInOrderAndUnknownOnesAreLeftOut(t *testing.T) {
	got, seen := maildirFlags([]string{`\Seen`, `\Recent`, `\Deleted`, `\Answered`, `\Flagged`, `\Draft`, "$Forwarded", `\FLAGGED`})
	if got != "DFFRST" || !seen {
		t.Fatalf("%q %v", got, seen)
	}
	if got, seen := maildirFlags(nil); got != "" || seen {
		t.Fatalf("%q %v", got, seen)
	}
}

// ---- attachments zip -----------------------------------------------------------------------------------------------------

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestAnAttachmentsZipHoldsEachDistinctFileOnceAndAnIndexOfEveryMessage(t *testing.T) {
	f := newFixture(t, 10)
	pdf := []byte("%PDF-1.4 the same contract in two messages\n")
	txt := []byte("notes for the second message\n")
	other := []byte("a different file with the same name as the first\n")
	logo := []byte("\x89PNG pretend this is a logo")
	raws := map[string]string{
		"att1@example.test": rawWith("att1@example.test", "Files one", "see attached", testAtt{name: "contract.pdf", ctype: "application/pdf", data: pdf}, testAtt{name: "logo.png", ctype: "image/png", cid: "logo1", data: logo}),
		"att2@example.test": rawWith("att2@example.test", "Files two", "again", testAtt{name: "contract copy.pdf", ctype: "application/pdf", data: pdf}, testAtt{name: "notes.txt", ctype: "text/plain", data: txt}),
		"att3@example.test": rawWith("att3@example.test", "Files three", "another contract", testAtt{name: "contract.pdf", ctype: "application/pdf", data: other}),
		"att4@example.test": rawFor("att4@example.test", "Files four", "no attachment at all"),
	}
	for _, id := range sortedKeys(raws) { // in a fixed order: which name a file shared by two messages gets depends on it
		raw := raws[id]
		f.srv.add("INBOX", id, strings.SplitN(strings.SplitN(raw, "Subject: ", 2)[1], "\r\n", 2)[0])
		f.srv.setBody(id, raw)
	}
	f.sync("INBOX")
	e := f.exporter(100)

	x := f.export(e, search.Selection{Query: "files"}, "attachments-zip")
	if x.State != "done" || x.Done != 4 || !strings.HasSuffix(x.Filename, ".zip") {
		t.Fatalf("%+v", x)
	}
	files := zipEntries(t, f.download(e, x.ID))
	if got := sortedKeys(files); strings.Join(got, "|") != "_index.csv|contract-2.pdf|contract.pdf|notes.txt" {
		t.Fatalf("the distinct files, flat: %v", got)
	}
	if !bytes.Equal(files["contract.pdf"], pdf) && !bytes.Equal(files["contract.pdf"], other) {
		t.Fatalf("contents are intact")
	}
	rows, err := csv.NewReader(bytes.NewReader(files["_index.csv"])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != strings.Join(attachmentIndexHeader, ",") {
		t.Fatalf("%v", rows[0])
	}
	results := map[string]int{}
	hashRows := map[string]int{}
	for _, r := range rows[1:] {
		results[strings.SplitN(r[5], ":", 2)[0]]++
		if r[1] != "" {
			hashRows[r[1]]++
			if sha(files[r[0]]) != r[1] {
				t.Errorf("the index says %s is %s", r[0], r[1])
			}
		}
	}
	// Three messages carried a contract (two with the same content), one carried notes, one a logo shown inside the message.
	if hashRows[sha(pdf)] != 2 || hashRows[sha(other)] != 1 || hashRows[sha(txt)] != 1 || len(rows) != 1+5 {
		t.Fatalf("every message that carried a file is listed: %v\n%v", hashRows, rows)
	}
	if results["saved"] != 3 || results["same file as one already in the zip"] != 1 || results["left out"] != 1 {
		t.Fatalf("%v", results)
	}

	// One folder for each message, named as the .eml of the message would be.
	y, err := e.CreateWith(t.Context(), f.uid, search.Selection{Query: "files"}, "attachments-zip", ExportOptions{Layout: LayoutByMessage})
	if err != nil {
		t.Fatal(err)
	}
	files = zipEntries(t, f.download(e, y.ID))
	var dirs []string
	for name := range files {
		if name != "_index.csv" {
			if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_sender_example.test_Files_(one|two|three)/[^/]+$`).MatchString(name) {
				t.Errorf("a file in the folder of its message: %q", name)
			}
			dirs = append(dirs, name)
		}
	}
	if len(dirs) != 3 {
		t.Fatalf("each distinct file once: %v", dirs)
	}
	if _, err := e.CreateWith(t.Context(), f.uid, search.Selection{Query: "files"}, "attachments-zip", ExportOptions{Layout: "nested"}); err == nil {
		t.Errorf("a layout that does not exist is refused")
	}
	if _, err := e.CreateWith(t.Context(), f.uid, search.Selection{Query: "files"}, "csv", ExportOptions{Layout: LayoutFlat}); err == nil {
		t.Errorf("a layout is the attachments zip's option only")
	}
}

func TestAnAttachmentOverTheCapIsSkippedAndSaidSo(t *testing.T) {
	f := newFixture(t, 10)
	big := bytes.Repeat([]byte("0123456789abcdef"), (21<<20)/16) // 21 MiB, over the 20 MiB cap
	small := []byte("small")
	raw := rawWith("big1@example.test", "Big one", "two files", testAtt{name: "huge.bin", ctype: "application/octet-stream", data: big}, testAtt{name: "small.txt", ctype: "text/plain", data: small})
	f.srv.add("INBOX", "big1@example.test", "Big one")
	f.srv.setBody("big1@example.test", raw)
	f.sync("INBOX")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "big"}, "attachments-zip")
	if x.State != "done" || x.Done != 1 {
		t.Fatalf("%+v", x)
	}
	files := zipEntries(t, f.download(e, x.ID))
	if _, ok := files["huge.bin"]; ok || !bytes.Equal(files["small.txt"], small) {
		t.Fatalf("%v", sortedKeys(files))
	}
	rows, _ := csv.NewReader(bytes.NewReader(files["_index.csv"])).ReadAll()
	found := false
	for _, r := range rows[1:] {
		if r[3] == "huge.bin" && strings.HasPrefix(r[5], "skipped: larger than 20 MB") && r[2] == fmt.Sprint(len(big)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the index says what was skipped: %v", rows)
	}
	// The scratch file of the index is gone.
	if entries, _ := os.ReadDir(filepath.Join(e.Dir, userDir(f.uid))); len(entries) != 1 {
		t.Fatalf("only the export is left in the folder: %v", entries)
	}
}

// What is kept while an attachments zip is written is the index (in a scratch file) and a hash for each distinct file, not the
// files: writing 3,000 distinct attachments of 200 KB (600 MB) leaves the heap where it was.
func TestAnAttachmentsZipIsStreamed(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	e := &Exports{root: root}
	if err := root.Mkdir("u1", 0o700); err != nil {
		t.Fatal(err)
	}
	var out countWriter
	w, err := newExportWriter("attachments-zip", &out, writerEnv{Opts: ExportOptions{Layout: LayoutFlat}, Spool: e.spool(1)})
	if err != nil {
		t.Fatal(err)
	}
	base := heapAfterGC()
	var peak uint64
	for i := 0; i < 3000; i++ {
		data := make([]byte, 200<<10)
		for j := range data {
			data[j] = byte((i*131 + j*7) ^ (j >> 5))
		}
		raw := rawWith(fmt.Sprintf("s%d@example.test", i), "Stream", "x", testAtt{name: "file.bin", ctype: "application/octet-stream", data: data})
		r := exportRow{ID: int64(i), ReceivedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Subject: "Stream", FromAddr: "a@example.test", Mailbox: "INBOX"}
		if err := w.add(r, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		if i%500 == 499 {
			peak = max(peak, heapAfterGC())
		}
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	grown := int64(peak) - int64(base)
	t.Logf("3,000 attachments of 200 KB: %.0f MB of content, %.0f MB written, heap grew by %.1f MB", 3000*0.2, float64(out.n)/1e6, float64(grown)/1e6)
	if grown > 50<<20 {
		t.Fatalf("the heap grew by %d MB", grown>>20)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "u1")); len(entries) != 0 {
		t.Fatalf("the scratch file is removed: %v", entries)
	}
}

// ---- PDF -----------------------------------------------------------------------------------------------------------------

func pdfText(t *testing.T, data []byte, args ...string) string {
	t.Helper()
	path, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext is not installed")
	}
	f := filepath.Join(t.TempDir(), "out.pdf")
	if err := os.WriteFile(f, data, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(path, append(args, f, "-")...).CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext: %v\n%s", err, out)
	}
	return string(out)
}

func bundleRows(n int) ([]exportRow, [][]byte) {
	var rows []exportRow
	var raws [][]byte
	for i := 0; i < n; i++ {
		subject := fmt.Sprintf("Subject %03d: café déjà vu", i)
		body := fmt.Sprintf("Bonjour,\r\nthis is message %03d. Some accents: é è ê ç ñ ü ł č, and a long line %s\r\n", i, strings.Repeat("word ", 40))
		rows = append(rows, exportRow{ID: int64(i + 1), ReceivedAt: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour), Subject: subject, FromName: "Zoë Müller", FromAddr: "zoe@example.test",
			To: []string{"alice@example.test"}, Mailbox: "INBOX", MessageID: fmt.Sprintf("p%d@example.test", i)})
		if i%10 == 0 {
			raws = append(raws, []byte(rawWith(fmt.Sprintf("p%d@example.test", i), subject, body, testAtt{name: "invoice.pdf", ctype: "application/pdf", data: []byte(fmt.Sprintf("invoice %d", i))})))
		} else {
			raws = append(raws, []byte(rawFor(fmt.Sprintf("p%d@example.test", i), subject, body)))
		}
	}
	return rows, raws
}

func TestAPDFBundleOf200MessagesHasAnOutlineAndContents(t *testing.T) {
	rows, raws := bundleRows(200)
	var out bytes.Buffer
	w, err := newExportWriter("pdf", &out, writerEnv{Sel: search.Selection{Query: "café"}, Now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	before := heapAfterGC()
	start := time.Now()
	for i := range rows {
		if err := w.add(rows[i], raws[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	pdf := out.Bytes()
	t.Logf("200 messages: %d KB, %s, heap now %+d MB", len(pdf)/1024, time.Since(start).Round(time.Millisecond), (int64(heapAfterGC())-int64(before))>>20)

	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.Contains(pdf, []byte("%%EOF")) {
		t.Fatal("not a PDF")
	}
	// The outline: the bookmark of each message.
	if m := regexp.MustCompile(`/Type /Outlines\s+/Count (\d+)`).FindSubmatch(pdf); m == nil || string(m[1]) != "200" {
		t.Fatalf("the outline has %q entries, want 200", m)
	}
	if n := len(regexp.MustCompile(`/Parent \d+ 0 R\s+(/Prev \d+ 0 R\s+)?(/Next \d+ 0 R\s+)?/Dest \[ \d+ 0 R /XYZ`).FindAll(pdf, -1)); n != 200 {
		t.Fatalf("%d outline items, want 200", n)
	}
	// One link for each line of the contents.
	links := regexp.MustCompile(`/Subtype /Link[^>]*/Dest \[\d+ 0 R /XYZ`).FindAll(pdf, -1)
	if len(links) != 200 {
		t.Fatalf("%d links, want 200", len(links))
	}
	if path, err := exec.LookPath("qpdf"); err == nil {
		f := filepath.Join(t.TempDir(), "b.pdf")
		_ = os.WriteFile(f, pdf, 0o600)
		if out, err := exec.Command(path, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	}

	// Read it as text (when pdftotext is there): the contents lists every message, with page numbers, and so does the body.
	text := pdfText(t, pdf)
	for _, i := range []int{0, 1, 99, 198, 199} {
		subj := fmt.Sprintf("Subject %03d: café déjà vu", i)
		if strings.Count(text, subj) < 3 { // in the contents, as a heading and in the running footer of the message
			if strings.Count(text, subj) < 2 {
				t.Errorf("%q should be in the contents and as a heading, found %d times", subj, strings.Count(text, subj))
			}
		}
	}
	if !strings.Contains(text, "Franking export") || !strings.Contains(text, "200 messages") || !strings.Contains(text, "Zoë Müller") {
		t.Errorf("the cover: %.300s", text)
	}
	if !strings.Contains(text, "ł č") || !strings.Contains(text, "é è ê ç ñ ü") {
		t.Errorf("accents survive")
	}
	if !strings.Contains(text, "Contents") || !strings.Contains(text, sha([]byte("invoice 10"))) || !strings.Contains(text, "invoice.pdf") {
		t.Errorf("the contents and an attachment with its hash")
	}
	if !regexp.MustCompile(`Page 1 of \d+`).MatchString(text) {
		t.Errorf("page numbers with the total")
	}
	info := pdfText(t, pdf, "-f", "2", "-l", "2") // the contents page: rows with the page where each message starts
	if !regexp.MustCompile(`1\.\s+2026-03-01`).MatchString(info) {
		t.Errorf("the first page of the contents: %.400s", info)
	}
}

func TestAPDFOfOneMessageHasNoCoverAndSurvivesOddText(t *testing.T) {
	raw := rawFor("one@example.test", "Emoji 😀 and 日本語 in the subject", "Text with a tab\there, a control \x01 char, and 😀 日本語 and a_very_long_word_"+strings.Repeat("x", 300)+"\r\n")
	var out bytes.Buffer
	w, _ := newExportWriter("pdf", &out, writerEnv{Now: time.Now()})
	r := exportRow{ID: 1, ReceivedAt: time.Now(), Subject: "Emoji 😀", FromAddr: "a@example.test", Mailbox: "INBOX"}
	if err := w.add(r, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`/Type /Outlines\s+/Count (\d+)`).FindSubmatch(out.Bytes()); m == nil || string(m[1]) != "1" {
		t.Errorf("one bookmark and no contents: %q", m)
	}
	text := pdfText(t, out.Bytes())
	if strings.Contains(text, "Contents") || !strings.Contains(text, "Page 1 of 1") || !strings.Contains(text, "Text with a tab") {
		t.Errorf("%.300s", text)
	}
}

func TestAPDFExportThroughTheJobHasTheMessagesAttachmentsAndALimit(t *testing.T) {
	f := newFixture(t, 50)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("j%d@example.test", i)
		f.srv.add("INBOX", id, fmt.Sprintf("Pdfjob %d", i))
		f.srv.setBody(id, rawWith(id, fmt.Sprintf("Pdfjob %d", i), fmt.Sprintf("Le texte du message %d, avec des accents : é à ç.", i), testAtt{name: "relevé.pdf", ctype: "application/pdf", data: []byte("data")}))
	}
	f.sync("INBOX")
	e := f.exporter(100)
	x := f.export(e, search.Selection{Query: "pdfjob"}, "pdf")
	if x.State != "done" || x.Done != 5 || !strings.HasSuffix(x.Filename, ".pdf") {
		t.Fatalf("%+v", x)
	}
	pdf := f.download(e, x.ID)
	text := pdfText(t, pdf)
	for _, want := range []string{"Le texte du message 3, avec des accents : é à ç.", "relevé.pdf", sha([]byte("data")), "Pdfjob 4", `search "pdfjob"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%.600s", want, text)
		}
	}
}

func TestAPDFHasALimitOnMessages(t *testing.T) {
	f := newFixture(t, 10)
	for i := 0; i < 3; i++ {
		f.srv.add("INBOX", fmt.Sprintf("pl%d@example.test", i), fmt.Sprintf("Pdflimit %d", i))
	}
	f.sync("INBOX")
	e := f.exporter(100)
	e.PDFMax = 2
	if _, err := e.Create(t.Context(), f.uid, search.Selection{Query: "pdflimit"}, "pdf"); !errors.Is(err, ErrExportFormatLimit) {
		t.Fatalf("%v", err)
	}
	if _, err := e.Create(t.Context(), f.uid, search.Selection{Query: "pdflimit"}, "csv"); err != nil {
		t.Fatalf("the limit is the PDF's only: %v", err)
	}
}

// Messages go into the zip one at a time, so what is held does not grow with their size: 5,000 messages of 100 KB (500 MB).
func TestAMaildirZipIsStreamed(t *testing.T) {
	var out countWriter
	w, err := newExportWriter("maildir-zip", &out, writerEnv{})
	if err != nil {
		t.Fatal(err)
	}
	base := heapAfterGC()
	var peak uint64
	chunk := bytes.Repeat([]byte("Some mail text, fairly repetitive.\r\n"), (100<<10)/36)
	for i := 0; i < 5000; i++ {
		raw := append([]byte(fmt.Sprintf("Subject: m%d\r\n\r\n", i)), chunk...)
		r := exportRow{ID: int64(i), ReceivedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Mailbox: "INBOX", Delimiter: "/", Flags: []string{`\Seen`}}
		if err := w.add(r, raw); err != nil {
			t.Fatal(err)
		}
		if i%1000 == 999 {
			peak = max(peak, heapAfterGC())
		}
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	grown := int64(peak) - int64(base)
	t.Logf("5,000 messages of 100 KB: %.0f MB of mail, %.1f MB written, heap grew by %.1f MB", 5000*0.1, float64(out.n)/1e6, float64(grown)/1e6)
	if grown > 50<<20 {
		t.Fatalf("the heap grew by %d MB", grown>>20)
	}
}
