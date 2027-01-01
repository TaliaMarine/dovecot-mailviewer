package bundles

import (
	"bufio"
	"net/textproto"
	"slices"
	"strings"
	"testing"
)

func header(t *testing.T, raw string) textproto.MIMEHeader {
	t.Helper()
	h, err := textproto.NewReader(bufio.NewReader(strings.NewReader(strings.ReplaceAll(raw, "\n", "\r\n") + "\r\n\r\n"))).ReadMIMEHeader()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHeaderSignals(t *testing.T) {
	for _, c := range []struct {
		name, raw, from string
		want            []string
	}{
		{"nothing at all", "Subject: hi", "example.org", []string{}},
		{"a newsletter through Mailchimp", "List-Unsubscribe: <https://example.us1.list-manage.com/unsubscribe?u=1>, <mailto:unsub@example.org>\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\nPrecedence: bulk\nReturn-Path: <bounce-123@mcsv.net>",
			"example.org", []string{SigBulk, SigESPPrefix + "mailchimp", SigPathOther, SigUnsub, SigUnsubOne}},
		{"an automatic message", "Auto-Submitted: auto-generated\nX-Auto-Response-Suppress: All\nReturn-Path: <>", "service.example", []string{SigAuto, SigNullPath, SigSuppress}},
		{"an out-of-office reply", "Auto-Submitted: auto-replied", "example.org", []string{SigAutoReply}},
		{"Auto-Submitted: no is no signal", "Auto-Submitted: no", "example.org", []string{}},
		{"the same domain in Return-Path is no signal", "Return-Path: <bounces@mail.example.org>", "example.org", []string{}},
		{"a sender on behalf of another domain", "Sender: <lists@other.example>", "example.org", []string{SigSenderOther}},
		{"Precedence: list and a header of a sending service", "Precedence: list\nX-SG-EID: abc", "example.org", []string{SigBulk, SigESPPrefix + "sendgrid"}},
		{"an ordinary Precedence", "Precedence: first-class", "example.org", []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Signals(header(t, c.raw), c.from)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			if got == nil {
				t.Fatal("never nil: nil means not read")
			}
		})
	}
}

func TestEveryHeaderTheScorerReadsIsAskedFor(t *testing.T) {
	for _, h := range []string{"List-Unsubscribe", "List-Unsubscribe-Post", "Auto-Submitted", "Precedence", "X-Auto-Response-Suppress", "Return-Path", "Sender"} {
		if !slices.Contains(HeaderFields, h) {
			t.Errorf("%s is read by Signals but never fetched", h)
		}
	}
}
