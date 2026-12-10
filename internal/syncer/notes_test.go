package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func TestANoteIsPrivateFoundByItsWordsAndMarkedOnTheHit(t *testing.T) {
	f := newFixture(t, 10)
	f.srv.add("INBOX", "n1@example.test", "Contract with Acme")
	f.srv.add("INBOX", "n2@example.test", "Lunch")
	f.sync("INBOX")
	svc, ctx := f.service(), context.Background()
	id := f.idOf("Contract with Acme")

	if _, err := svc.GetNote(ctx, f.uid, id); !errors.Is(err, search.ErrNoteNotFound) {
		t.Fatalf("no note yet: %v", err)
	}
	n, err := svc.SetNote(ctx, f.uid, id, "Call the lawyer about clause 7 before Friday.")
	if err != nil || !strings.Contains(n.Text, "clause 7") {
		t.Fatalf("%+v %v", n, err)
	}
	if got := f.shown("has:note"); !slices.Equal(got, []string{"Contract with Acme"}) {
		t.Fatalf("has:note: %v", got)
	}
	if got := f.shown("note:lawyer"); !slices.Equal(got, []string{"Contract with Acme"}) {
		t.Fatalf("note:lawyer: %v", got)
	}
	if got := f.shown("note:nothing-like-this"); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if got := f.shown("-has:note"); !slices.Equal(got, []string{"Lunch"}) {
		t.Fatalf("-has:note: %v", got)
	}
	// A note is not part of the text search: the body of the message is what a word search reads.
	if got := f.shown("lawyer"); len(got) != 0 {
		t.Fatalf("a note is found with note:, not as the message's text: %v", got)
	}
	hits := f.search("contract")
	if len(hits) != 1 || !hits[0].HasNote {
		t.Fatalf("the hit says it has a note: %+v", hits)
	}
	if hits := f.search("lunch"); len(hits) != 1 || hits[0].HasNote {
		t.Fatalf("%+v", hits)
	}
	// Replacing keeps one note.
	if _, err := svc.SetNote(ctx, f.uid, id, "Done."); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.GetNote(ctx, f.uid, id); got.Text != "Done." {
		t.Fatalf("%+v", got)
	}
	if f.count("select count(*) from notes") != 1 {
		t.Fatal("one note for a message")
	}
	for _, bad := range []string{"", "   \n\t", strings.Repeat("x", search.MaxNote+1)} {
		if _, err := svc.SetNote(ctx, f.uid, id, bad); !errors.Is(err, search.ErrNoteText) {
			t.Errorf("%d characters must be refused: %v", len(bad), err)
		}
	}
	if _, err := svc.SetNote(ctx, f.uid, 999999, "x"); !errors.Is(err, search.ErrNotIndexed) {
		t.Errorf("a message that is not in the index: %v", err)
	}
	if err := svc.DeleteNote(ctx, f.uid, id); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteNote(ctx, f.uid, id); !errors.Is(err, search.ErrNoteNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestAMessageIsFoundByItsPlaceOnTheServer(t *testing.T) {
	f := newFixture(t, 10)
	uid := f.srv.add("INBOX", "p1@example.test", "Placed")
	f.sync("INBOX")
	var validity int64
	if err := f.pool.QueryRow(context.Background(), `select uidvalidity from message_locations limit 1`).Scan(&validity); err != nil {
		t.Fatal(err)
	}
	got, err := f.service().ContentIDOf(context.Background(), f.uid, "INBOX", uint32(validity), uid)
	if err != nil || got != f.idOf("Placed") {
		t.Fatalf("%d %v", got, err)
	}
	if _, err := f.service().ContentIDOf(context.Background(), f.uid, "INBOX", uint32(validity), uid+50); !errors.Is(err, search.ErrNotIndexed) {
		t.Fatalf("%v", err)
	}
}

func TestATagColourIsOneOfTheThemesTenHues(t *testing.T) {
	f := newFixture(t, 10)
	svc, ctx := f.service(), context.Background()
	for _, ok := range []string{"", "hue-1", "hue-10"} {
		if _, err := svc.CreateTag(ctx, f.uid, "colour "+ok, ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"#ff0000", "red", "hue-0", "hue-11", "hue-1; drop"} {
		if _, err := svc.CreateTag(ctx, f.uid, "bad "+bad, bad); !errors.Is(err, search.ErrTagColor) {
			t.Errorf("%q must be refused: %v", bad, err)
		}
	}
	tg := f.tag("Plain")
	got, err := svc.UpdateTag(ctx, f.uid, tg.ID, nil, strp("hue-4"))
	if err != nil || got.Color != "hue-4" || got.Name != "Plain" {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = svc.UpdateTag(ctx, f.uid, tg.ID, strp("Renamed"), strp(""))
	if err != nil || got.Color != "" || got.Name != "Renamed" {
		t.Fatalf("an empty colour takes it away: %+v %v", got, err)
	}
	if _, err := svc.UpdateTag(ctx, f.uid, tg.ID, nil, strp("blue")); !errors.Is(err, search.ErrTagColor) {
		t.Fatalf("%v", err)
	}
}
