package syncer

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

func (f *fixture) service() *search.Service {
	return &search.Service{Users: f.users, Now: func() time.Time { return time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC) }}
}

func folderCounts(f search.Facets) map[string]int {
	out := map[string]int{}
	for _, m := range f.Mailboxes {
		out[m.Name] = m.Count
	}
	return out
}

// The folder facet leaves out the query's own in: terms, so choosing INBOX does not hide Archive.
func TestFacetsCountWithoutTheirOwnFilter(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()

	all, err := svc.Facets(ctx, f.uid, "")
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 4 || !slices.Equal([]int{all.WithAttachments, all.WithoutAttachment}, []int{1, 3}) {
		t.Fatalf("everything: %+v", all)
	}
	if got := folderCounts(all); got["INBOX"] != 3 || got["Archive"] != 1 {
		t.Fatalf("folders of everything: %v", got)
	}

	narrow, err := svc.Facets(ctx, f.uid, "in:INBOX from:acme")
	if err != nil {
		t.Fatal(err)
	}
	if narrow.Total != 1 {
		t.Fatalf("the query matches one message: %+v", narrow)
	}
	if got := folderCounts(narrow); got["INBOX"] != 1 || got["Archive"] != 1 {
		t.Fatalf("with in:INBOX chosen, Archive must still count its match: %v", got)
	}

	withAtt, err := svc.Facets(ctx, f.uid, "has:attachment")
	if err != nil {
		t.Fatal(err)
	}
	if withAtt.Total != 1 || withAtt.WithAttachments != 1 || withAtt.WithoutAttachment != 3 {
		t.Fatalf("has:attachment chosen: the attachment counts must not be narrowed by it: %+v", withAtt)
	}
}

func TestTheTimelineLeavesOutItsOwnDateTerms(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()
	month := func(q string) map[string]int {
		t.Helper()
		b, err := svc.Histogram(ctx, f.uid, q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		out := map[string]int{}
		for _, x := range b {
			out[x.Month] = x.Count
		}
		return out
	}
	both := map[string]int{"2019-05": 1, "2025-03": 3}
	for _, q := range []string{"", "after:2025-03-01", "older:1y", "date:2025-03"} {
		if got := month(q); len(got) != 2 || got["2019-05"] != both["2019-05"] || got["2025-03"] != both["2025-03"] {
			t.Errorf("%q: %v, want the whole span %v", q, got, both)
		}
	}
	if got := month("budget"); len(got) != 1 || got["2025-03"] != 1 {
		t.Errorf("budget: %v", got)
	}
	if got := month("from:acme"); got["2025-03"] != 2 || len(got) != 1 {
		t.Errorf("from:acme: %v", got)
	}
}

// The facets refuse what search refuses, with the same positions.
func TestFacetsRefuseAQueryThatDoesNotParse(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	for _, fn := range []func() error{
		func() error { _, err := f.service().Facets(ctx, f.uid, "budget cat:x"); return err },
		func() error { _, err := f.service().Histogram(ctx, f.uid, `"open`); return err },
	} {
		var e *query.Error
		if err := fn(); !errors.As(err, &e) {
			t.Errorf("got %v, want a positioned error", err)
		}
	}
}

// A hit says which copy to open, and what the server last said about it.
func TestAHitCarriesItsCopyAndFlags(t *testing.T) {
	f := seedArchive(t)
	hits, err := f.service().Search(context.Background(), f.uid, "budget", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("%d hits", len(hits))
	}
	h := hits[0]
	if h.Mailbox != "INBOX" || h.UID == 0 || h.UIDValidity == 0 {
		t.Errorf("the copy to open is not named: %+v", h)
	}
	if !h.Flagged || h.Seen || h.Answered {
		t.Errorf("flags: flagged %v seen %v answered %v, want flagged only", h.Flagged, h.Seen, h.Answered)
	}
}
