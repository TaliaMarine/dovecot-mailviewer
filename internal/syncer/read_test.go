package syncer

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
)

func (f *fixture) setRead(content string, read bool) {
	f.t.Helper()
	q := "insert into read_state (content_id) select id from contents where stable_key = $1 on conflict do nothing"
	if !read {
		q = "delete from read_state where content_id = (select id from contents where stable_key = $1)"
	}
	if _, err := f.pool.Exec(context.Background(), q, "mid:"+content); err != nil {
		f.t.Fatal(err)
	}
}

// Read state is the app's own (G-03a): is:unread and is:read follow it, never the server's \Seen flag.
func TestIsUnreadAndIsReadFollowTheAppsOwnState(t *testing.T) {
	f := seedArchive(t)
	// Nothing has been read in the app yet: everything is unread, whatever the server's \Seen says.
	if got := f.shown("is:unread"); len(got) != 4 {
		t.Fatalf("unread at first: %v", got)
	}
	f.setRead("m1@example.test", true)
	f.setRead("old@example.test", true)
	if got := f.shown("is:unread"); !slices.Equal(got, []string{"Invoice 4471", "Lunch?"}) {
		t.Fatalf("unread after reading two: %v", got)
	}
	if got := f.shown("is:read"); !slices.Equal(got, []string{"Budget review", "Old contract"}) {
		t.Fatalf("read: %v", got)
	}
	hit := f.hitOf("budget")
	if !hit.Read {
		t.Errorf("the hit does not say it is read")
	}
	if hit.Seen {
		t.Errorf("the server's flag is unchanged by the app: this message was never \\Seen on the server")
	}
}

// The service writes read state in the app and never on the server: the server's flags are the same before and after.
func TestSettingReadStateNeverChangesTheServer(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()
	budget := f.hitOf("budget")
	before := append([]string(nil), f.srv.folders["INBOX"].msgs[1].Flags...)

	if err := svc.SetRead(ctx, f.uid, search.MessageRef{Mailbox: budget.Mailbox, Validity: budget.UIDValidity, UID: budget.UID}, true); err != nil {
		t.Fatal(err)
	}
	if got := f.shown("is:read budget"); len(got) != 1 {
		t.Fatalf("the message is not read in the app: %v", got)
	}
	if err := svc.SetRead(ctx, f.uid, search.MessageRef{Mailbox: budget.Mailbox, Validity: budget.UIDValidity, UID: budget.UID}, false); err != nil {
		t.Fatal(err)
	}
	if got := f.shown("is:unread budget"); len(got) != 1 {
		t.Fatalf("the message is not unread again: %v", got)
	}
	if !slices.Equal(before, f.srv.folders["INBOX"].msgs[1].Flags) {
		t.Fatalf("the server's flags changed: %v -> %v", before, f.srv.folders["INBOX"].msgs[1].Flags)
	}
}

// idOf is the id the API gives a hit: the copy it is shown from.
func idOf(h search.Hit) string { return mailbox.EncodeID(h.Mailbox, h.UIDValidity, h.UID) }

// A page of the folder list asks which rows are read: one query, answered with the same ids it was given.
func TestTheFolderListLooksUpReadStateInOneQuery(t *testing.T) {
	f := seedArchive(t)
	ctx := context.Background()
	svc := f.service()
	budget := f.hitOf("budget")
	lunch := f.hitOf("pizza")
	if err := svc.SetRead(ctx, f.uid, search.MessageRef{Mailbox: budget.Mailbox, Validity: budget.UIDValidity, UID: budget.UID}, true); err != nil {
		t.Fatal(err)
	}
	ids := []string{idOf(budget), idOf(lunch), "not-an-id"}
	read, err := svc.ReadIDs(ctx, f.uid, ids)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read, []string{idOf(budget)}) {
		t.Fatalf("read: %v, want only the budget message", read)
	}
	if read, _ := svc.ReadIDs(ctx, f.uid, nil); len(read) != 0 {
		t.Fatalf("no ids, no read: %v", read)
	}
}

func TestMarkingAMessageThatIsNotInTheIndex(t *testing.T) {
	f := seedArchive(t)
	err := f.service().SetRead(context.Background(), f.uid, search.MessageRef{Mailbox: "INBOX", Validity: 1, UID: 999}, true)
	if !errors.Is(err, search.ErrNotInIndex) {
		t.Fatalf("%v", err)
	}
}
