package bundles

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func sigs(s ...string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func TestTheScorerSortsTypicalMail(t *testing.T) {
	pdf := Attachment{Name: "invoice-2026-0412.pdf", Mime: "application/pdf"}
	cases := []struct {
		name    string
		m       Message
		want    Bundle
		atLeast float64 // the confidence it must reach; 0 means it must stay below Unsure
		why     string  // a phrase that must be among the reasons
	}{
		{"a friend you write to", Message{FromAddr: "alice@example.org", FromName: "Alice Martin", Subject: "Re: dinner on friday?", Signals: sigs(), ToCount: 1, Threaded: true, Replies: 4},
			Human, 0.95, "you wrote to this sender 4 times"},
		{"a first mail from a person", Message{FromAddr: "bram@example.org", FromName: "Bram Peeters", Subject: "Photos from the weekend", Signals: sigs(), ToCount: 1},
			Human, 0, "no list or automatic headers"},
		{"mail you sent", Message{FromAddr: "me@example.org", Subject: "Draft for Monday", Signals: sigs(), SentByYou: true, ToCount: 1},
			Human, 0.95, "you sent it"},
		{"a newsletter with every header", Message{FromAddr: "news@shop.example", FromName: "Shop", Subject: "Our weekly digest", ListID: "shop.example", Signals: sigs(SigBulk, SigUnsub, SigUnsubOne, "esp:mailchimp")},
			Newsletters, 0.95, "List-Unsubscribe header"},
		{"a newsletter with only List-Unsubscribe", Message{FromAddr: "hello@blog.example", FromName: "The Blog", Subject: "Ten things we learned", Signals: sigs(SigUnsub)},
			Newsletters, Unsure, "you never replied to this sender"},
		{"an English invoice with a PDF", Message{FromAddr: "billing@acme.example", FromName: "Acme Billing", Subject: "Your invoice #0412 from Acme", Snippet: "Amount due: €120.00",
			Signals: sigs(), Attachments: []Attachment{pdf}}, Receipts, 0.95, "“invoice” in the subject"},
		{"a Dutch invoice", Message{FromAddr: "administratie@bakkerij.example", Subject: "Factuur 2026-0412", Signals: sigs(),
			Attachments: []Attachment{{Name: "factuur_2026-0412.pdf", Mime: "application/pdf"}}}, Receipts, 0.9, "“factuur” in the subject"},
		{"a French invoice", Message{FromAddr: "client@fournisseur.example", Subject: "Votre facture de mars", Signals: sigs(),
			Attachments: []Attachment{{Name: "facture.pdf", Mime: "application/pdf"}}}, Receipts, 0.9, ""},
		{"a German invoice", Message{FromAddr: "buchhaltung@firma.example", Subject: "Ihre Rechnung Nr. 88", Signals: sigs(),
			Attachments: []Attachment{{Name: "Rechnung_88.pdf", Mime: "application/pdf"}}}, Receipts, 0.9, ""},
		{"an invoice whose only hint is the attachment", Message{FromAddr: "noreply@pay.example", Subject: "Your monthly statement", Signals: sigs(),
			Attachments: []Attachment{{Name: "Invoice_2026_03.pdf", Mime: "application/pdf"}}}, Receipts, 0, ""},
		{"a booking confirmation", Message{FromAddr: "confirm@bookingdesk.example", FromName: "Booking Desk", Subject: "Your tickets for Amsterdam → Lisbon on 28 April", Signals: sigs(), ToCount: 1},
			Receipts, 0, ""},
		{"a GitHub notification, which carries list headers", Message{FromAddr: "notifications@github.com", FromName: "Some User", Subject: "Re: [org/repo] Fix the build (PR #12)",
			ListID: "repo.org.github.com", Signals: sigs(SigUnsub), Threaded: true}, Notifications, 0.8, ""},
		{"a system mail from no-reply", Message{FromAddr: "no-reply@service.example", Subject: "Your export is ready", Signals: sigs(SigAuto)},
			Notifications, 0.9, "Auto-Submitted header"},
		{"an out-of-office answer", Message{FromAddr: "carol@example.org", FromName: "Carol Jansen", Subject: "Automatic reply: holiday", Signals: sigs(SigAutoReply), Threaded: true},
			Notifications, Unsure, "an automatic reply"},
		{"a verification code", Message{FromAddr: "no-reply@accounts.example", Subject: "Your verification code", Snippet: "Your code is 482913. It expires in 10 minutes.", Signals: sigs(SigAuto)},
			Security, 0.9, "“verification code” in the subject"},
		{"a password reset in Dutch", Message{FromAddr: "noreply@dienst.example", Subject: "Wachtwoord opnieuw instellen", Signals: sigs()},
			Security, Unsure, ""},
		{"a sign-in alert", Message{FromAddr: "security@bank.example", Subject: "New sign-in to your account", Signals: sigs()}, Security, 0.9, ""},
		{"a calendar invitation", Message{FromAddr: "dave@example.org", FromName: "Dave Smit", Subject: "Invitation: Sprint planning @ Tue 10:00", Signals: sigs(SigCalendar), ToCount: 5},
			Calendar, 0.9, "a calendar invitation (text/calendar)"},
		{"an .ics attachment", Message{FromAddr: "eva@example.org", Subject: "Meeting next week", Signals: sigs(),
			Attachments: []Attachment{{Name: "meeting.ics", Mime: "text/calendar"}}}, Calendar, Unsure, "an .ics attachment"},
		{"a cold sales mail", Message{FromAddr: "jake@growthco.example", FromName: "Jake Miller", Subject: "Quick question about your website", Snippet: "Hi, I came across your company and wanted to ...",
			Signals: sigs(), ToCount: 1}, Outreach, 0.8, "first contact: no earlier conversation"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Score(&c.m)
			if r.Bundle != c.want {
				t.Fatalf("got %s (%.2f, %v), want %s; probabilities %v", r.Bundle, r.Confidence, r.Why, c.want, r.P)
			}
			if c.atLeast > 0 && r.Confidence < c.atLeast {
				t.Errorf("confidence %.2f, want at least %.2f (%v)", r.Confidence, c.atLeast, r.Why)
			}
			if c.atLeast == 0 && r.Confidence >= Unsure {
				t.Errorf("confidence %.2f: this one is a judgement call and should stay under %.2f", r.Confidence, Unsure)
			}
			if c.why != "" && !contains(r.Why, c.why) {
				t.Errorf("the reasons %v lack %q", r.Why, c.why)
			}
			if len(r.Why) == 0 || len(r.Why) > 3 {
				t.Errorf("one to three reasons: %v", r.Why)
			}
		})
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestAWordIsFoundAtTheStartOfAWordOnly(t *testing.T) {
	for _, c := range []struct {
		s, w string
		want bool
	}{
		{"your invoice is ready", "invoice", true}, {"invoices attached", "invoice", true}, {"factuurnummer 12", "factuur", true},
		{"manufacture update", "facture", false}, {"a reçu is attached", "reçu", true}, {"pre-invoice", "invoice", true}, {"xinvoice", "invoice", false},
		{"invoice", "invoice", true}, {"", "invoice", false},
	} {
		if got := containsWord(c.s, c.w); got != c.want {
			t.Errorf("containsWord(%q, %q) = %v, want %v", c.s, c.w, got, c.want)
		}
	}
}

func TestNothingToGoOnIsHumanAndNotSure(t *testing.T) {
	r := Score(&Message{FromAddr: "x@y.example", Subject: "hello"})
	if r.Bundle != Human || r.Confidence >= Unsure {
		t.Fatalf("%+v", r)
	}
	// Headers the server could not give are not evidence that there were none.
	r2 := Score(&Message{FromAddr: "x@y.example", Subject: "hello", Signals: sigs(SigUnknown)})
	if r2.Confidence >= r.Confidence+0.2 {
		t.Fatalf("unknown headers must not raise the confidence: %.2f then %.2f", r.Confidence, r2.Confidence)
	}
}

func TestProbabilitiesAreProbabilitiesAndPersonalIsNeverPicked(t *testing.T) {
	for _, m := range []Message{
		{}, {FromAddr: "a@b.example", Signals: sigs(SigUnsub, SigBulk, SigAuto), Subject: "invoice verification code invitation: quick question"},
		{SentByYou: true, Replies: 99, ToCount: 40, Subject: strings.Repeat("invoice ", 50)},
	} {
		r := Score(&m)
		sum := 0.0
		for i, p := range r.P {
			if p < 0 || p > 1 || math.IsNaN(p) {
				t.Fatalf("P[%d] = %v", i, p)
			}
			sum += p
		}
		if math.Abs(sum-1) > 1e-9 {
			t.Fatalf("the probabilities add to %v", sum)
		}
		if r.Bundle == Personal || r.Prob(Personal) != 0 {
			t.Fatal("the scorer never picks Personal")
		}
		if r.Confidence != r.Prob(r.Bundle) {
			t.Fatalf("the confidence is the probability of the winner: %v vs %v", r.Confidence, r.Prob(r.Bundle))
		}
	}
}

func TestTheTaxonomyParses(t *testing.T) {
	for in, want := range map[string]Bundle{"Human": Human, "receipts": Receipts, "receipt": Receipts, "Receipts and invoices": Receipts,
		"newsletter": Newsletters, "NOTIFICATION": Notifications, " security ": Security, "personal": Personal} {
		if got, ok := Parse(in); !ok || got != want {
			t.Errorf("Parse(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "spam", "human;drop"} {
		if _, ok := Parse(in); ok {
			t.Errorf("%q is no bundle", in)
		}
	}
	if len(All) != nBundles || All[iPersonal].Bundle != Personal || All[iPersonal].Scored {
		t.Fatal("the taxonomy and the scorer's indexes must agree, and Personal is off")
	}
}

// The bar of 06 §2 is under one millisecond for a message. It is far under.
func TestScoringIsFast(t *testing.T) {
	m := Message{FromAddr: "notifications@github.com", FromName: "Some User", Subject: "Re: [org/repo] Fix the build (PR #12) — invoice for €12,50", Snippet: strings.Repeat("lorem ipsum dolor ", 20),
		ListID: "repo.org.github.com", Signals: sigs(SigUnsub, "esp:sendgrid"), Threaded: true, Attachments: []Attachment{{Name: "a.pdf", Mime: "application/pdf"}, {Name: "b.png", Mime: "image/png"}}}
	const n = 20000
	start := time.Now()
	for range n {
		Score(&m)
	}
	per := time.Since(start) / n
	t.Logf("SCORE %s per message (%.0f per second)", per, float64(time.Second)/float64(per))
	if per > 500*time.Microsecond {
		t.Fatalf("%s per message: the bar is 1 ms and this should be tens of microseconds", per)
	}
}

func BenchmarkScore(b *testing.B) {
	m := Message{FromAddr: "a@b.example", FromName: "A B", Subject: "Invoice " + fmt.Sprint(42), Signals: sigs(SigUnsub)}
	for range b.N {
		Score(&m)
	}
}
