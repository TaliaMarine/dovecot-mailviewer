package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/tokens"
)

var q4TXT = []byte("the plan for the fourth quarter")

// filesArchive is a mailbox for the file browser. Files: contract.pdf (sent three times), logo.png, photo.png, icon.svg, notes.txt, q4.txt.
//
//	Contract   INBOX          carol@other.test    1 Mar 2025  contract.pdf, logo.png   tag Clients/Acme/Invoices
//	Re: Contract Sent         me@example.test     2 Mar 2025  contract-signed.pdf      tag Clients/Globex
//	Again      INBOX          dave@example.test   5 Mar 2025  Contract.PDF, photo.png  (no tag)
//	Vector     INBOX          dave@example.test   6 Mar 2025  icon.svg                 (no tag)
//	Notes      INBOX          erin@example.test   3 Mar 2024  notes.txt                tag Personal
//	Q4 plan    Projects/Q4    carol@other.test    2 Apr 2025  q4.txt                   tag Clients/Acme
//	Acme chat  INBOX          carol@other.test    7 Mar 2025  (no attachment)         tag Clients/Acme
func filesArchive(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 10)
	f.srv.folder("Sent").special = "sent"
	for _, m := range []mailSpec{
		{id: "a1", subject: "Contract", from: "Carol <carol@other.test>", to: []string{me}, at: day(1, 9), body: "See the contract.",
			atts: []att{{"contract.pdf", "application/pdf", contractPDF}, {"logo.png", "image/png", logoPNG}}},
		{folder: "Sent", id: "a2", subject: "Re: Contract", from: me, to: []string{"carol@other.test"}, at: day(2, 9), inReplyTo: "a1", body: "Signed.",
			atts: []att{{"contract-signed.pdf", "application/pdf", contractPDF}}},
		{id: "c1", subject: "Again", from: "Dave <dave@example.test>", to: []string{me}, at: day(5, 9), body: "Once more.",
			atts: []att{{"Contract.PDF", "application/pdf", contractPDF}, {"photo.png", "image/png", otherPNG}}},
		{id: "s1", subject: "Vector", from: "Dave <dave@example.test>", to: []string{me}, at: day(6, 9), body: "An icon.",
			atts: []att{{"icon.svg", "image/svg+xml", vectorSVG}}},
		{id: "n1", subject: "Notes", from: "Erin <erin@example.test>", to: []string{me}, at: time.Date(2024, 3, 3, 9, 0, 0, 0, time.UTC), body: "Notes.",
			atts: []att{{"notes.txt", "text/plain", notesTXT}}},
		{folder: "Projects/Q4", id: "p1", subject: "Q4 plan", from: "Carol <carol@other.test>", to: []string{me}, at: time.Date(2025, 4, 2, 9, 0, 0, 0, time.UTC), body: "The plan.",
			atts: []att{{"q4.txt", "text/plain", q4TXT}}},
		{id: "m0", subject: "Acme chat", from: "Carol <carol@other.test>", to: []string{me}, at: day(7, 9), body: "Just a chat."},
	} {
		f.put(m)
	}
	f.syncEvery()
	f.sync("Projects/Q4")
	for tag, subjects := range map[string][]string{
		"Clients/Acme/Invoices": {"Contract"},
		"Clients/Globex":        {"Re: Contract"},
		"Personal":              {"Notes"},
		"Clients/Acme":          {"Q4 plan", "Acme chat"},
	} {
		f.tag(tag)
		ids := make([]int64, len(subjects))
		for i, s := range subjects {
			ids[i] = f.idOf(s)
		}
		f.apply(f.stage(search.Selection{IDs: ids}, search.TagAdd, tag).ID)
	}
	return f
}

func (f *fixture) dirs(root string, path []string, q string) []search.Dir {
	f.t.Helper()
	return f.dirsAs(context.Background(), root, path, q)
}

func (f *fixture) dirsAs(ctx context.Context, root string, path []string, q string) []search.Dir {
	f.t.Helper()
	d, err := f.service().Dirs(ctx, f.uid, root, path, q)
	if err != nil {
		f.t.Fatalf("dirs %s %v %q: %v", root, path, q, err)
	}
	return d
}

func (f *fixture) files(root string, path []string, p search.FilesParams) search.FilesPage {
	f.t.Helper()
	return f.filesAs(context.Background(), root, path, p)
}

func (f *fixture) filesAs(ctx context.Context, root string, path []string, p search.FilesParams) search.FilesPage {
	f.t.Helper()
	page, err := f.service().Files(ctx, f.uid, root, path, p)
	if err != nil {
		f.t.Fatalf("files %s %v %+v: %v", root, path, p, err)
	}
	return page
}

func dirNames(ds []search.Dir) []string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.Name)
	}
	return out
}

func dirOf(t *testing.T, ds []search.Dir, name string) search.Dir {
	t.Helper()
	for _, d := range ds {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("no directory %q in %v", name, dirNames(ds))
	return search.Dir{}
}

// fileNames are the names of the files of a page, sorted: the name the newest message in the directory gave each.
func fileNames(p search.FilesPage) []string {
	out := []string{}
	for _, it := range p.Items {
		out = append(out, it.Filename)
	}
	slices.Sort(out)
	return out
}

func wantDir(t *testing.T, ds []search.Dir, name string, files, msgs int, children bool) search.Dir {
	t.Helper()
	d := dirOf(t, ds, name)
	if d.Files != files || d.Messages != msgs || d.HasChildren != children {
		t.Errorf("%s: files %d messages %d children %v, want %d %d %v", name, d.Files, d.Messages, d.HasChildren, files, msgs, children)
	}
	return d
}

func TestTheLabelTreeNestsTagsAndCountsFilesNotMessagesTwice(t *testing.T) {
	f := filesArchive(t)
	root := f.dirs(search.RootLabel, nil, "")
	if !slices.Equal(dirNames(root), []string{"Clients", "Personal", "(no label)"}) {
		t.Fatalf("the root: %v", dirNames(root))
	}
	// Clients holds three distinct files: contract.pdf sits in two of its directories and counts once.
	clients := wantDir(t, root, "Clients", 3, 3, true)
	if clients.Query != `tag:"Clients/*"` || !clients.QueryExact || clients.Pseudo || !slices.Equal(clients.Path, []string{"Clients"}) {
		t.Errorf("Clients: %+v", clients)
	}
	wantDir(t, root, "Personal", 1, 1, false)
	nl := wantDir(t, root, "(no label)", 3, 2, false)
	if !nl.Pseudo || nl.Query != "-has:tag" || !slices.Equal(nl.Path, []string{"(no label)"}) {
		t.Errorf("(no label): %+v", nl)
	}

	inClients := f.dirs(search.RootLabel, []string{"Clients"}, "")
	if !slices.Equal(dirNames(inClients), []string{"Acme", "Globex"}) {
		t.Fatalf("under Clients: %v", dirNames(inClients))
	}
	acme := wantDir(t, inClients, "Acme", 3, 2, true)
	if acme.Query != `tag:"Clients/Acme/*"` || !slices.Equal(acme.Path, []string{"Clients", "Acme"}) {
		t.Errorf("Acme: %+v", acme)
	}
	wantDir(t, inClients, "Globex", 1, 1, false)
	// The path is not case-sensitive, as tag names are not.
	if got := f.dirs(search.RootLabel, []string{"clients", "ACME"}, ""); !slices.Equal(dirNames(got), []string{"Invoices"}) {
		t.Errorf("under clients/ACME: %v", dirNames(got))
	} else {
		wantDir(t, got, "Invoices", 2, 1, false)
	}
	// A path that is no directory has no children and no files.
	if got := f.dirs(search.RootLabel, []string{"Nope"}, ""); len(got) != 0 {
		t.Errorf("Nope: %v", got)
	}
	if got := f.files(search.RootLabel, []string{"Nope"}, search.FilesParams{Recursive: true}); len(got.Items) != 0 || got.Total != 0 {
		t.Errorf("Nope files: %+v", got)
	}
}

func TestAFileUnderTwoLabelsIsInBothAndLabelledByItsNewestMessage(t *testing.T) {
	f := filesArchive(t)
	inv := f.files(search.RootLabel, []string{"Clients", "Acme", "Invoices"}, search.FilesParams{})
	glo := f.files(search.RootLabel, []string{"Clients", "Globex"}, search.FilesParams{})
	if !slices.Equal(fileNames(inv), []string{"contract.pdf", "logo.png"}) || inv.Total != 2 {
		t.Fatalf("Invoices: %v total %d", fileNames(inv), inv.Total)
	}
	if !slices.Equal(fileNames(glo), []string{"contract-signed.pdf"}) || glo.Total != 1 {
		t.Fatalf("Globex: %v", fileNames(glo))
	}
	a, b := bySHAItems(inv)[shaOf(contractPDF)], glo.Items[0]
	if a.SHA256 != b.SHA256 || a.SHA256 != shaOf(contractPDF) {
		t.Fatalf("not the same file: %s %s", a.SHA256, b.SHA256)
	}
	// What each directory shows of the file is what its own messages say: the newest message in the directory, and its labels.
	if !slices.Equal(a.Labels, []string{"Clients/Acme/Invoices"}) || a.Latest.Subject != "Contract" || a.Preview != "pdf" {
		t.Errorf("in Invoices: labels %v latest %q preview %s", a.Labels, a.Latest.Subject, a.Preview)
	}
	if !slices.Equal(b.Labels, []string{"Clients/Globex"}) || b.Latest.Subject != "Re: Contract" || b.Latest.Mailbox != "Sent" {
		t.Errorf("in Globex: labels %v latest %q in %s", b.Labels, b.Latest.Subject, b.Latest.Mailbox)
	}
	// Show in folder: one path per label and one in each other root, for the newest message.
	want := map[string][]string{
		"label":  {"Clients", "Globex"},
		"person": {"example.test", "me@example.test"},
		"folder": {"Sent"},
		"date":   {"2025", "03"},
		"type":   {"pdf", "pdf"},
	}
	for _, p := range b.Paths {
		if w, ok := want[p.Root]; !ok || !slices.Equal(p.Path, w) {
			t.Errorf("path in %s: %v, want %v", p.Root, p.Path, w)
		}
		delete(want, p.Root)
	}
	if len(want) != 0 {
		t.Errorf("no path in %v", want)
	}
	// Directly in Clients/Acme is only what is tagged exactly so; recursively it holds the subtree, each file once.
	direct := f.files(search.RootLabel, []string{"Clients", "Acme"}, search.FilesParams{})
	if !slices.Equal(fileNames(direct), []string{"q4.txt"}) || direct.Items[0].Preview != "text" {
		t.Errorf("direct: %v", fileNames(direct))
	}
	sub := f.files(search.RootLabel, []string{"Clients", "Acme"}, search.FilesParams{Recursive: true})
	if !slices.Equal(fileNames(sub), []string{"contract.pdf", "logo.png", "q4.txt"}) || sub.Total != 3 {
		t.Errorf("subtree: %v total %d", fileNames(sub), sub.Total)
	}
	// Nothing sits directly at the root of the tags or in a directory that only has other directories.
	if got := f.files(search.RootLabel, nil, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly at the root: %v", fileNames(got))
	}
	if got := f.files(search.RootLabel, []string{"Clients"}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly in Clients: %v", fileNames(got))
	}
	// Files with no label.
	nl := f.files(search.RootLabel, []string{search.NoLabelDir}, search.FilesParams{})
	if !slices.Equal(fileNames(nl), []string{"Contract.PDF", "icon.svg", "photo.png"}) {
		t.Errorf("(no label): %v", fileNames(nl))
	}
	if it := bySHAItems(nl)[shaOf(vectorSVG)]; it.Preview != "none" || !slices.Equal(it.Labels, []string{}) {
		t.Errorf("icon.svg: preview %q labels %v", it.Preview, it.Labels)
	}
}

func bySHAItems(p search.FilesPage) map[string]search.FileItem {
	out := map[string]search.FileItem{}
	for _, it := range p.Items {
		out[it.SHA256] = it
	}
	return out
}

func TestTheQueryOnScreenScopesCountsAndListings(t *testing.T) {
	f := filesArchive(t)
	// ext:pdf leaves the PDFs: the files of a message are cut down too, not only the messages.
	root := f.dirs(search.RootLabel, nil, "ext:pdf")
	if !slices.Equal(dirNames(root), []string{"Clients", "(no label)"}) {
		t.Fatalf("ext:pdf: %v", dirNames(root))
	}
	wantDir(t, root, "Clients", 1, 2, true)
	wantDir(t, root, "(no label)", 1, 1, false)
	if got := f.files(search.RootLabel, []string{"Clients", "Acme"}, search.FilesParams{Query: "ext:pdf", Recursive: true}); !slices.Equal(fileNames(got), []string{"contract.pdf"}) {
		t.Errorf("Acme, ext:pdf: %v", fileNames(got))
	}
	// A message-level query keeps the files of the messages it selects.
	root = f.dirs(search.RootLabel, nil, "from:carol")
	wantDir(t, root, "Clients", 3, 2, true)
	if len(root) != 1 {
		t.Errorf("from:carol: %v", dirNames(root))
	}
	// A query with an OR or a group is one operand beside the directory.
	got := f.files(search.RootLabel, []string{"Clients"}, search.FilesParams{Query: "(from:carol OR from:dave) has:image", Recursive: true})
	if !slices.Equal(fileNames(got), []string{"logo.png"}) {
		t.Errorf("group: %v", fileNames(got))
	}
	// Words of the body.
	if root := f.dirs(search.RootLabel, nil, "signed"); !slices.Equal(dirNames(root), []string{"Clients"}) {
		t.Errorf("a word: %v", dirNames(root))
	}
	// A query that cannot be read is the person's mistake.
	if _, err := f.service().Dirs(context.Background(), f.uid, search.RootLabel, nil, "from:"); err == nil {
		t.Error("a broken query was accepted")
	}
}

func TestIgnoredMailIsInNoDirectoryCountOrListing(t *testing.T) {
	f := filesArchive(t)
	ctx := context.Background()
	f.ignoreHit(f.hitOf("subject:Vector"))
	types := f.dirs(search.RootType, []string{"image"}, "")
	if !slices.Equal(dirNames(types), []string{"png"}) {
		t.Fatalf("by hand, the svg is gone: %v", dirNames(types))
	}
	wantDir(t, f.dirs(search.RootType, nil, ""), "image", 2, 2, true)
	wantDir(t, f.dirs(search.RootLabel, nil, ""), "(no label)", 2, 1, false)
	if got := f.files(search.RootType, nil, search.FilesParams{Recursive: true}); slices.Contains(fileNames(got), "icon.svg") {
		t.Errorf("listed: %v", fileNames(got))
	}
	// A rule hides what it matches, in every root.
	rule := f.createRule("Erin", "from:erin")
	if got := f.dirs(search.RootLabel, nil, ""); slices.Contains(dirNames(got), "Personal") {
		t.Errorf("a rule: %v", dirNames(got))
	}
	if got := f.dirs(search.RootDate, nil, ""); !slices.Equal(dirNames(got), []string{"2025"}) {
		t.Errorf("a rule, dates: %v", dirNames(got))
	}
	if got := f.dirs(search.RootPerson, []string{"example.test"}, ""); slices.Contains(dirNames(got), "erin@example.test") {
		t.Errorf("a rule, people: %v", dirNames(got))
	}
	if got := f.files(search.RootLabel, []string{"Personal"}, search.FilesParams{Recursive: true}); len(got.Items) != 0 || got.Total != 0 {
		t.Errorf("a rule, files: %v", fileNames(got))
	}
	f.deleteRule(rule.ID)
	if got := f.dirs(search.RootLabel, nil, ""); !slices.Contains(dirNames(got), "Personal") {
		t.Errorf("the rule is gone: %v", dirNames(got))
	}
	// The browser never shows the Ignored view, whatever the query says.
	for _, q := range []string{"is:ignored", "in:ignored", "budget is:ignored"} {
		if _, err := f.service().Dirs(ctx, f.uid, search.RootLabel, nil, q); !errors.Is(err, search.ErrFilesIgnored) {
			t.Errorf("dirs %q: %v", q, err)
		}
		if _, err := f.service().Files(ctx, f.uid, search.RootLabel, nil, search.FilesParams{Query: q, Recursive: true}); !errors.Is(err, search.ErrFilesIgnored) {
			t.Errorf("files %q: %v", q, err)
		}
	}
	// An ignored file with a visible copy stays.
	f.ignoreHit(f.hitOf("subject:Again"))
	if got := f.files(search.RootLabel, nil, search.FilesParams{Recursive: true}); !slices.Contains(fileNames(got), "contract-signed.pdf") {
		t.Errorf("the visible copy: %v", fileNames(got))
	}
	if got := f.files(search.RootLabel, []string{search.NoLabelDir}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("(no label) is empty now: %v", fileNames(got))
	}
	// And a folder that is named like the Ignored view cannot open it: it is listed, but no search can name it (its Query is empty).
	f.put(mailSpec{folder: "Ignored", id: "i1", subject: "In a folder", from: "Carol <carol@other.test>", to: []string{me}, at: day(9, 9), body: "Hi.",
		atts: []att{{"hidden.pdf", "application/pdf", []byte("%PDF-1.4 hidden")}}})
	f.sync("Ignored")
	d := dirOf(t, f.dirs(search.RootFolder, nil, ""), "Ignored")
	if d.Query != "" || d.QueryExact || d.Files != 1 {
		t.Errorf("a folder called Ignored: %+v", d)
	}
	if got := f.files(search.RootFolder, []string{"Ignored"}, search.FilesParams{Recursive: true}); !slices.Equal(fileNames(got), []string{"hidden.pdf"}) {
		t.Errorf("a folder called Ignored lists its own files and not the ignored mail: %v", fileNames(got))
	}
}

func TestAnAgentSeesDirectoriesAndFilesInsideItsRestrictionsOnly(t *testing.T) {
	f := filesArchive(t)
	f.lens("Carol", "from:carol")
	ctx := agentCtx(tokens.Restrictions{Lenses: []string{"Carol"}})

	root := f.dirsAs(ctx, search.RootLabel, nil, "")
	if !slices.Equal(dirNames(root), []string{"Clients"}) {
		t.Fatalf("the agent's tags: %v", dirNames(root))
	}
	wantDir(t, root, "Clients", 3, 2, true)
	if got := f.dirsAs(ctx, search.RootLabel, []string{"Clients"}, ""); !slices.Equal(dirNames(got), []string{"Acme"}) {
		t.Errorf("Globex is outside: %v", dirNames(got))
	}
	if got := f.filesAs(ctx, search.RootLabel, []string{"Clients", "Globex"}, search.FilesParams{}); len(got.Items) != 0 || got.Total != 0 {
		t.Errorf("Globex files: %v", fileNames(got))
	}
	// The same file is carried outside the restriction too: the agent counts only the copies inside.
	inv := f.filesAs(ctx, search.RootLabel, []string{"Clients"}, search.FilesParams{Recursive: true})
	if it := bySHAItems(inv)[shaOf(contractPDF)]; it.Copies != 1 || it.Filename != "contract.pdf" {
		t.Errorf("contract.pdf as the agent sees it: %+v", it.ShelfItem)
	}
	if got := f.dirsAs(ctx, search.RootPerson, nil, ""); !slices.Equal(dirNames(got), []string{"other.test"}) {
		t.Errorf("people: %v", dirNames(got))
	}
	if got := f.dirsAs(ctx, search.RootFolder, nil, ""); !slices.Equal(dirNames(got), []string{"INBOX", "Projects"}) {
		t.Errorf("folders: %v", dirNames(got))
	}
	if got := f.dirsAs(ctx, search.RootType, nil, ""); len(got) != 3 {
		t.Errorf("types: %v", dirNames(got))
	}
	wantDir(t, f.dirsAs(ctx, search.RootType, nil, ""), "pdf", 1, 1, true)
	// The agent never gets the Ignored view, and a query for it is refused before it gets that far.
	if _, err := f.service().Dirs(ctx, f.uid, search.RootLabel, nil, "is:ignored"); !errors.Is(err, search.ErrFilesIgnored) {
		t.Errorf("agent, is:ignored: %v", err)
	}
	// And it cannot widen what it may see with its own query.
	if got := f.dirsAs(ctx, search.RootLabel, nil, "from:dave OR from:me OR in:Sent"); len(got) != 0 {
		t.Errorf("a wider query: %v", dirNames(got))
	}
	// An agent's restriction that cannot be read sees nothing at all.
	broken := search.WithAgent(context.Background(), "from:")
	if _, err := f.service().Dirs(broken, f.uid, search.RootLabel, nil, ""); err == nil {
		t.Error("a broken restriction was accepted")
	}
}

func TestPeopleAreOrganisationsThenAddresses(t *testing.T) {
	f := filesArchive(t)
	root := f.dirs(search.RootPerson, nil, "")
	if !slices.Equal(dirNames(root), []string{"example.test", "other.test"}) {
		t.Fatalf("organisations: %v", dirNames(root))
	}
	// example.test: contract.pdf is sent by two of its people and counts once for the organisation.
	org := wantDir(t, root, "example.test", 4, 4, true)
	if org.Query != "from:@example.test" || !org.QueryExact {
		t.Errorf("example.test: %+v", org)
	}
	wantDir(t, root, "other.test", 3, 2, true)
	people := f.dirs(search.RootPerson, []string{"example.test"}, "")
	if !slices.Equal(dirNames(people), []string{"dave@example.test", "erin@example.test", "me@example.test"}) {
		t.Fatalf("people: %v", dirNames(people))
	}
	dave := wantDir(t, people, "dave@example.test", 3, 2, false)
	if dave.Title != "Dave" || dave.Query != "from:dave@example.test" || !slices.Equal(dave.Path, []string{"example.test", "dave@example.test"}) {
		t.Errorf("dave: %+v", dave)
	}
	wantDir(t, people, "me@example.test", 1, 1, false)
	if got := f.dirs(search.RootPerson, []string{"example.test", "dave@example.test"}, ""); len(got) != 0 {
		t.Errorf("below an address: %v", got)
	}
	if got := f.files(search.RootPerson, []string{"example.test", "dave@example.test"}, search.FilesParams{}); !slices.Equal(fileNames(got), []string{"Contract.PDF", "icon.svg", "photo.png"}) {
		t.Errorf("dave's files: %v", fileNames(got))
	}
	if got := f.files(search.RootPerson, []string{"example.test"}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly in an organisation: %v", fileNames(got))
	}
	if got := f.files(search.RootPerson, []string{"example.test"}, search.FilesParams{Recursive: true}); got.Total != 4 {
		t.Errorf("the organisation: %d", got.Total)
	}
}

func TestFoldersFollowTheMailboxHierarchy(t *testing.T) {
	f := filesArchive(t)
	root := f.dirs(search.RootFolder, nil, "")
	if !slices.Equal(dirNames(root), []string{"INBOX", "Projects", "Sent"}) {
		t.Fatalf("folders: %v", dirNames(root))
	}
	wantDir(t, root, "INBOX", 5, 4, false)
	proj := wantDir(t, root, "Projects", 1, 1, true)
	// Projects is no folder itself (only Projects/Q4 is), so its subtree is that one folder.
	if proj.Query != `in:"Projects/Q4"` || !proj.QueryExact {
		t.Errorf("Projects: %+v", proj)
	}
	if sent := wantDir(t, root, "Sent", 1, 1, false); sent.Query != `in:"Sent"` {
		t.Errorf("Sent: %+v", sent)
	}
	q4 := f.dirs(search.RootFolder, []string{"Projects"}, "")
	if !slices.Equal(dirNames(q4), []string{"Q4"}) || q4[0].Files != 1 || !slices.Equal(q4[0].Path, []string{"Projects", "Q4"}) {
		t.Errorf("Projects: %+v", q4)
	}
	if got := f.files(search.RootFolder, []string{"Projects"}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly in Projects: %v", fileNames(got))
	}
	for _, p := range []search.FilesParams{{Recursive: true}, {}} {
		path := []string{"Projects"}
		if !p.Recursive {
			path = []string{"Projects", "Q4"}
		}
		if got := f.files(search.RootFolder, path, p); !slices.Equal(fileNames(got), []string{"q4.txt"}) {
			t.Errorf("%v %+v: %v", path, p, fileNames(got))
		}
	}
	// A folder's own files only: not the subfolders'. Make Projects a folder with a message of its own.
	f.put(mailSpec{folder: "Projects", id: "p0", subject: "Projects top", from: "Carol <carol@other.test>", to: []string{me}, at: day(9, 9), body: "Top.",
		atts: []att{{"top.pdf", "application/pdf", []byte("%PDF-1.4 top")}}})
	f.sync("Projects")
	proj = wantDir(t, f.dirs(search.RootFolder, nil, ""), "Projects", 2, 2, true)
	if proj.Query != `(in:"Projects" OR in:"Projects/Q4")` {
		t.Errorf("Projects now: %q", proj.Query)
	}
	if got := f.files(search.RootFolder, []string{"Projects"}, search.FilesParams{}); !slices.Equal(fileNames(got), []string{"top.pdf"}) {
		t.Errorf("directly in Projects: %v", fileNames(got))
	}
	if got := f.files(search.RootFolder, []string{"Projects"}, search.FilesParams{Recursive: true}); !slices.Equal(fileNames(got), []string{"q4.txt", "top.pdf"}) {
		t.Errorf("Projects, recursively: %v", fileNames(got))
	}
}

func TestDatesAreYearsThenMonths(t *testing.T) {
	f := filesArchive(t)
	root := f.dirs(search.RootDate, nil, "")
	if !slices.Equal(dirNames(root), []string{"2024", "2025"}) {
		t.Fatalf("years: %v", dirNames(root))
	}
	wantDir(t, root, "2024", 1, 1, true)
	y := wantDir(t, root, "2025", 5, 5, true)
	if y.Query != "date:2025" {
		t.Errorf("2025: %+v", y)
	}
	months := f.dirs(search.RootDate, []string{"2025"}, "")
	if !slices.Equal(dirNames(months), []string{"03", "04"}) {
		t.Fatalf("months: %v", dirNames(months))
	}
	if m := wantDir(t, months, "03", 4, 4, false); m.Query != "date:2025-03" || !slices.Equal(m.Path, []string{"2025", "03"}) {
		t.Errorf("March: %+v", m)
	}
	if got := f.files(search.RootDate, []string{"2025", "03"}, search.FilesParams{}); got.Total != 4 {
		t.Errorf("March: %v", fileNames(got))
	}
	if got := f.files(search.RootDate, []string{"2025"}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly in a year: %v", fileNames(got))
	}
	if got := f.files(search.RootDate, []string{"2025"}, search.FilesParams{Recursive: true}); got.Total != 5 {
		t.Errorf("the year: %v", fileNames(got))
	}
	for _, bad := range [][]string{{"x"}, {"2025", "13"}, {"2025", "3"}, {"25"}, {"2025", "03", "01"}} {
		if got := f.files(search.RootDate, bad, search.FilesParams{Recursive: true}); len(got.Items) != 0 {
			t.Errorf("%v: %v", bad, fileNames(got))
		}
	}
}

func TestTypesAreKindsThenExtensions(t *testing.T) {
	f := filesArchive(t)
	root := f.dirs(search.RootType, nil, "")
	if !slices.Equal(dirNames(root), []string{"document", "image", "pdf"}) {
		t.Fatalf("kinds: %v", dirNames(root))
	}
	wantDir(t, root, "document", 2, 2, true)
	img := wantDir(t, root, "image", 3, 3, true)
	if img.QueryExact || !strings.Contains(img.Query, "has:image") {
		t.Errorf("image: %+v", img)
	}
	exts := f.dirs(search.RootType, []string{"image"}, "")
	if !slices.Equal(dirNames(exts), []string{"png", "svg"}) {
		t.Fatalf("image extensions: %v", dirNames(exts))
	}
	if png := wantDir(t, exts, "png", 2, 2, false); png.Query != "ext:png" || !slices.Equal(png.Path, []string{"image", "png"}) {
		t.Errorf("png: %+v", png)
	}
	if got := f.files(search.RootType, []string{"image", "png"}, search.FilesParams{}); !slices.Equal(fileNames(got), []string{"logo.png", "photo.png"}) {
		t.Errorf("png files: %v", fileNames(got))
	}
	if got := f.files(search.RootType, []string{"image"}, search.FilesParams{}); len(got.Items) != 0 {
		t.Errorf("directly in a kind: %v", fileNames(got))
	}
	if got := f.files(search.RootType, []string{"image"}, search.FilesParams{Recursive: true}); got.Total != 3 {
		t.Errorf("images: %v", fileNames(got))
	}
	if got := f.files(search.RootType, []string{"nonsense"}, search.FilesParams{Recursive: true}); len(got.Items) != 0 {
		t.Errorf("nonsense: %v", fileNames(got))
	}
	// A file with no extension.
	f.put(mailSpec{id: "r1", subject: "Readme", from: "Carol <carol@other.test>", to: []string{me}, at: day(9, 9), body: "Read.",
		atts: []att{{"README", "application/octet-stream", []byte("read me")}}})
	f.sync("INBOX")
	other := f.dirs(search.RootType, []string{"other"}, "")
	if !slices.Equal(dirNames(other), []string{"(none)"}) {
		t.Fatalf("other: %v", dirNames(other))
	}
	if got := f.files(search.RootType, []string{"other", "(none)"}, search.FilesParams{}); !slices.Equal(fileNames(got), []string{"README"}) {
		t.Errorf("(none): %v", fileNames(got))
	}
}

func TestFilesPageByKeysetInEveryOrder(t *testing.T) {
	f := filesArchive(t)
	for _, sort := range []string{"recent", "size", "copies"} {
		seen := map[string]bool{}
		cursor, pages := "", 0
		for {
			page := f.files(search.RootLabel, nil, search.FilesParams{Recursive: true, Limit: 2, Cursor: cursor, Sort: sort})
			pages++
			if page.Total != 6 || len(page.Items) > 2 {
				t.Fatalf("%s page %d: total %d items %d", sort, pages, page.Total, len(page.Items))
			}
			for _, it := range page.Items {
				if seen[it.SHA256] {
					t.Errorf("%s: %s twice", sort, it.Filename)
				}
				seen[it.SHA256] = true
			}
			if cursor = page.Next; cursor == "" {
				break
			}
		}
		if len(seen) != 6 || pages != 3 {
			t.Errorf("%s: %d files in %d pages", sort, len(seen), pages)
		}
	}
	if _, err := f.service().Files(context.Background(), f.uid, search.RootLabel, nil, search.FilesParams{Recursive: true, Cursor: "nonsense"}); !errors.Is(err, search.ErrShelfCursor) {
		t.Errorf("a bad cursor: %v", err)
	}
	if _, err := f.service().Files(context.Background(), f.uid, search.RootLabel, nil, search.FilesParams{Recursive: true, Sort: "name"}); !errors.Is(err, search.ErrShelfFilter) {
		t.Errorf("a bad sort: %v", err)
	}
	if _, err := f.service().Files(context.Background(), f.uid, search.RootLabel, []string{"Clients"}, search.FilesParams{Sort: "name"}); !errors.Is(err, search.ErrShelfFilter) {
		t.Errorf("a bad sort in a directory with no files: %v", err)
	}
}

func TestRootsAndPathsAreChecked(t *testing.T) {
	f := filesArchive(t)
	ctx := context.Background()
	if _, err := f.service().Dirs(ctx, f.uid, "everything", nil, ""); !errors.Is(err, search.ErrFileRoot) {
		t.Errorf("dirs, root: %v", err)
	}
	if _, err := f.service().Files(ctx, f.uid, "", nil, search.FilesParams{}); !errors.Is(err, search.ErrFileRoot) {
		t.Errorf("files, root: %v", err)
	}
	for _, path := range [][]string{{""}, {"a/b"}, make([]string, 13)} {
		if _, err := f.service().Dirs(ctx, f.uid, search.RootLabel, path, ""); !errors.Is(err, search.ErrFilePath) {
			t.Errorf("path %q: %v", path, err)
		}
	}
	// A slash is fine in a path of another root: a folder may be named so, when the server's delimiter is another.
	if _, err := f.service().Dirs(ctx, f.uid, search.RootFolder, []string{"a/b"}, ""); err != nil {
		t.Errorf("a folder path with a slash: %v", err)
	}
}

// A directory's Query is a query like any other: staging a bulk action with it selects exactly the messages of the directory.
func TestADirectorysQuerySelectsExactlyItsMessagesForBulkActions(t *testing.T) {
	f := filesArchive(t)
	ctx := context.Background()
	f.tag("Reviewed")

	acme := dirOf(t, f.dirs(search.RootLabel, []string{"Clients"}, ""), "Acme")
	// The messages that are tagged Clients/Acme or below, with or without a file: Contract, Q4 plan and Acme chat.
	b := f.stage(search.Selection{Query: acme.Query}, search.TagAdd, "Reviewed")
	if b.Matched != 3 || b.WouldChange != 3 {
		t.Fatalf("%s selects %d messages (would change %d), want 3", acme.Query, b.Matched, b.WouldChange)
	}
	// The ones that carry files are what the directory counts.
	b = f.stage(search.Selection{Query: acme.Query + " has:attachment"}, search.TagAdd, "Reviewed")
	if b.Matched != acme.Messages {
		t.Fatalf("with files: %d, the directory says %d", b.Matched, acme.Messages)
	}
	// Apply it and the tagged messages are exactly those of the directory.
	f.apply(b.ID)
	hits, err := f.service().Search(ctx, f.uid, "tag:Reviewed", 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := subjectsOf(hits); !slices.Equal(got, []string{"Contract", "Q4 plan"}) {
		t.Errorf("tagged: %v", got)
	}

	// The same holds for every directory of every root whose query is exact: the messages that carry files are the ones the directory counts.
	var walk func(root string, path []string, depth int)
	checked := 0
	walk = func(root string, path []string, depth int) {
		for _, d := range f.dirs(root, path, "") {
			if d.QueryExact {
				checked++
				b := f.stage(search.Selection{Query: d.Query + " has:attachment"}, search.TagAdd, "Reviewed")
				if b.Matched != d.Messages {
					t.Errorf("%s %v: %q selects %d, the directory counts %d", root, d.Path, d.Query, b.Matched, d.Messages)
				}
			} else if d.Query == "" && root != search.RootType {
				t.Errorf("%s %v has no query", root, d.Path)
			}
			if d.HasChildren && depth < 5 {
				walk(root, d.Path, depth+1)
			}
		}
	}
	for _, root := range []string{search.RootLabel, search.RootPerson, search.RootFolder, search.RootDate} {
		walk(root, nil, 0)
	}
	if checked < 20 {
		t.Errorf("only %d directories were checked", checked)
	}

	// And through the file listing: the files of a directory's query are the files of the directory.
	for _, root := range []string{search.RootLabel, search.RootPerson, search.RootFolder, search.RootDate} {
		for _, d := range f.dirs(root, nil, "") {
			if !d.QueryExact {
				continue
			}
			viaDir := f.files(root, d.Path, search.FilesParams{Recursive: true})
			viaQuery, err := f.service().Shelf(ctx, f.uid, search.ShelfParams{Query: d.Query, Limit: 200})
			if err != nil {
				t.Fatal(err)
			}
			if viaDir.Total != d.Files || viaQuery.Total != d.Files {
				t.Errorf("%s %v: %d files by the directory, %d by its query, %d counted", root, d.Path, viaDir.Total, viaQuery.Total, d.Files)
			}
		}
	}
}

func TestTwoUsersNeverSeeEachOthersDirectoriesOrFiles(t *testing.T) {
	u, control := storetest.Migrated(t, "files2")
	kr := storetest.NewKeyring(t)
	users := storetest.UserDBs(t, u, control, kr)
	alice, bob := storetest.NewUser(t, control, kr, "alice"), storetest.NewUser(t, control, kr, "bob")
	srvA, srvB := newFakeServer(), newFakeServer()
	srvA.put(mailSpec{id: "a1", subject: "Contract", from: "Carol <carol@other.test>", to: []string{me}, at: day(1, 9), body: "Contract.",
		atts: []att{{"contract.pdf", "application/pdf", contractPDF}}})
	srvB.put(mailSpec{id: "b1", subject: "Bob's own", from: "Bea <bea@bob.test>", to: []string{"bob@bob.test"}, at: day(2, 9), body: "Hi Bob.",
		atts: []att{{"bob.png", "image/png", logoPNG}, {"contract.pdf", "application/pdf", contractPDF}}})
	sy := New(users, connectorFunc(func(ctx context.Context, uid int64, fn func(Source) error) error {
		if uid == alice {
			return srvA.Do(ctx, uid, fn)
		}
		return srvB.Do(ctx, uid, fn)
	}), Config{})
	ctx := context.Background()
	svc := &search.Service{Users: users, Now: func() time.Time { return radarNow }}
	for _, id := range []int64{alice, bob} {
		if _, err := sy.Discover(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := sy.SyncMailbox(ctx, id, "INBOX"); err != nil {
			t.Fatal(err)
		}
	}
	tagAll := func(id int64, name string) {
		t.Helper()
		if _, err := svc.CreateTag(ctx, id, name, ""); err != nil {
			t.Fatal(err)
		}
		b, err := svc.StageBulk(ctx, id, search.Selection{Query: "has:attachment"}, search.BulkAction{Kind: search.TagAdd, Tag: name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ApplyBulk(ctx, id, b.ID); err != nil {
			t.Fatal(err)
		}
	}
	tagAll(alice, "Alices/Secret")
	tagAll(bob, "Bobs")
	for _, root := range search.FileRoots {
		da, err := svc.Dirs(ctx, alice, root, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		db, err := svc.Dirs(ctx, bob, root, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range db {
			if strings.Contains(strings.ToLower(d.Name), "alice") || d.Name == "other.test" {
				t.Errorf("%s: bob sees %q", root, d.Name)
			}
		}
		for _, d := range da {
			if d.Name == "Bobs" || d.Name == "bob.test" {
				t.Errorf("%s: alice sees %q", root, d.Name)
			}
		}
	}
	if got, _ := svc.Dirs(ctx, bob, search.RootLabel, []string{"Alices"}, ""); len(got) != 0 {
		t.Errorf("bob opens alice's tag: %v", dirNames(got))
	}
	page, err := svc.Files(ctx, bob, search.RootLabel, []string{"Alices", "Secret"}, search.FilesParams{})
	if err != nil || len(page.Items) != 0 {
		t.Errorf("bob lists alice's directory: %v %v", page.Items, err)
	}
	// The same file, in both: each sees the copies of their own.
	for id, want := range map[int64]int{alice: 1, bob: 1} {
		page, err := svc.Files(ctx, id, search.RootType, []string{"pdf"}, search.FilesParams{Recursive: true})
		if err != nil || len(page.Items) != 1 || page.Items[0].Copies != want {
			t.Errorf("user %d: %+v %v", id, page.Items, err)
		}
	}
	if page, _ := svc.Files(ctx, bob, search.RootLabel, []string{"Bobs"}, search.FilesParams{}); page.Total != 2 {
		t.Errorf("bob's own: %d", page.Total)
	}
}
