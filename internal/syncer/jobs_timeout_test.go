package syncer

import (
	"testing"
	"time"
)

// River gives a job one minute unless the worker says otherwise. The first pass over a folder of thousands of messages, and
// the reading of a user's pictures, take far longer, so their workers must say so: with the default, the first deployment
// cut every big folder off after a minute and retried it, one minute at a time.
func TestLongJobsAreNotLimitedToRiversDefaultMinute(t *testing.T) {
	if d := (&mailboxWorker{}).Timeout(nil); d < time.Hour {
		t.Fatalf("a pass over a folder may take hours: its timeout is %s", d)
	}
	if d := (&ocrWorker{}).Timeout(nil); d < time.Hour {
		t.Fatalf("reading pictures may take hours: its timeout is %s", d)
	}
	// The user pass and the poll only list folders and queue passes: the default is right for them.
	if d := (&userWorker{}).Timeout(nil); d != 0 {
		t.Fatalf("the user pass keeps River's default, got %s", d)
	}
	if LongJob >= 13*time.Hour {
		t.Fatalf("River's stuck-job rescue (13 hours, in the jobs package) must be longer than the longest job (%s)", LongJob)
	}
}
