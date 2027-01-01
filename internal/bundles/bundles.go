// Package bundles sorts mail by intent (docs/spec/06 §2): Human, Newsletters, Receipts and invoices, Notifications, Outreach,
// Security, Calendar and Personal. It has two halves that never meet the network or a database: the header signals a message is
// reduced to when its metadata is fetched (signals.go), and the scorer that turns a message's facts into a probability for each
// bundle with the reasons in words (score.go). The storage, the job and the search term that use them are in internal/search and
// internal/syncer.
package bundles

import "strings"

// Bundle is the stable name of a bundle: lower case, with dashes. It is what `bundle:` takes in a search and what is stored.
type Bundle string

// The bundles of 06 §2, in the order the sidebar lists them.
const (
	Human         Bundle = "human"
	Newsletters   Bundle = "newsletters"
	Receipts      Bundle = "receipts"
	Notifications Bundle = "notifications"
	Outreach      Bundle = "outreach"
	Security      Bundle = "security"
	Calendar      Bundle = "calendar"
	Personal      Bundle = "personal"
)

// Info describes a bundle for the person.
type Info struct {
	Bundle Bundle
	Label  string
	// About is one sentence on what the bundle holds.
	About string
	// Scored is whether the scorer ever picks it. Personal is off by default (06 §2): only a correction puts mail there.
	Scored bool
}

// All is the fixed taxonomy (kind=system).
var All = []Info{
	{Human, "Human", "People who write to you, and people you write to.", true},
	{Newsletters, "Newsletters", "Mailing lists and bulk mail you can unsubscribe from.", true},
	{Receipts, "Receipts and invoices", "Invoices, receipts, orders and payments.", true},
	{Notifications, "Notifications", "Automatic mail from services and systems.", true},
	{Outreach, "Outreach", "First contact from people who want something from you.", true},
	{Security, "Security", "Sign-in alerts, verification codes and password resets.", true},
	{Calendar, "Calendar", "Invitations and replies to them.", true},
	{Personal, "Personal", "Mail you put here yourself. Off by default: nothing is sorted here automatically.", false},
}

// aliases are other ways to write a bundle in a search: the singular forms the query language of 05 §1 lists, and the name as it
// is written in the sidebar.
var aliases = map[string]Bundle{
	"newsletter": Newsletters, "receipt": Receipts, "invoice": Receipts, "invoices": Receipts, "receipts-and-invoices": Receipts,
	"notification": Notifications,
}

// Parse reads a bundle from what a person typed, in any case. The second result is false for a name that is no bundle.
func Parse(s string) (Bundle, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	for _, i := range All {
		if string(i.Bundle) == s {
			return i.Bundle, true
		}
	}
	b, ok := aliases[s]
	return b, ok
}

// Label is the name shown to people.
func (b Bundle) Label() string {
	for _, i := range All {
		if i.Bundle == b {
			return i.Label
		}
	}
	return string(b)
}

// Names lists the bundle names for a message that says which are valid.
func Names() string {
	names := make([]string, len(All))
	for i, a := range All {
		names[i] = string(a.Bundle)
	}
	return strings.Join(names, ", ")
}
