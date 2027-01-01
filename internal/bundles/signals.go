package bundles

import (
	"net/mail"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
)

// Header signals: the few facts about a message's headers that the scorer uses, kept as a small set of words on the message so
// that the headers need not be read again. They are derived: a message's signals can be made again from the server at any time.
//
// The words are:
//
//	unsub            the message has a List-Unsubscribe header
//	unsub-one-click  and List-Unsubscribe-Post, so that one click unsubscribes (RFC 8058)
//	bulk             Precedence: bulk, list or junk
//	auto             Auto-Submitted says the message was made by a machine (anything but "no", and not an auto-reply)
//	auto-reply       Auto-Submitted: auto-replied (an out-of-office answer, say)
//	suppress         X-Auto-Response-Suppress is set: a system asking not to be answered automatically
//	null-path        the Return-Path is empty (<>): mail that is itself a report or a bounce
//	path-other       the Return-Path names another domain than the sender's
//	sender-other     the Sender header names another domain than the From header
//	esp:<name>       the mail went through a sending service (esp:mailchimp, esp:sendgrid ...)
//	calendar         the message has a text/calendar part
//	unknown          the headers could not be read: the server no longer had the message
const (
	SigUnsub       = "unsub"
	SigUnsubOne    = "unsub-one-click"
	SigBulk        = "bulk"
	SigAuto        = "auto"
	SigAutoReply   = "auto-reply"
	SigSuppress    = "suppress"
	SigNullPath    = "null-path"
	SigPathOther   = "path-other"
	SigSenderOther = "sender-other"
	SigESPPrefix   = "esp:"
	SigCalendar    = "calendar"
	SigUnknown     = "unknown"
)

// HeaderFields are the header fields the metadata pass asks for, next to the ones the sync needs. They are fetched with
// BODY.PEEK[HEADER.FIELDS (...)], which reads and changes nothing on the server.
var HeaderFields = []string{
	"List-Unsubscribe", "List-Unsubscribe-Post", "Auto-Submitted", "Precedence", "X-Auto-Response-Suppress",
	"Return-Path", "Sender", "Feedback-ID", "X-Mailgun-Sid", "X-SG-EID", "X-SES-Outgoing",
}

// espDomains name the sending services by the domains they put in Return-Path, Sender and unsubscribe links. A match is by the
// end of the domain.
var espDomains = []struct{ suffix, name string }{
	{"amazonses.com", "ses"}, {"sendgrid.net", "sendgrid"}, {"sendgrid.com", "sendgrid"}, {"mailgun.org", "mailgun"}, {"mailgun.net", "mailgun"},
	{"mcsv.net", "mailchimp"}, {"mailchimp.com", "mailchimp"}, {"list-manage.com", "mailchimp"}, {"rsgsv.net", "mailchimp"},
	{"mandrillapp.com", "mandrill"}, {"sparkpostmail.com", "sparkpost"}, {"sparkpostmail1.com", "sparkpost"},
	{"postmarkapp.com", "postmark"}, {"pm-bounces.com", "postmark"}, {"sendinblue.com", "brevo"}, {"brevo.com", "brevo"}, {"sibautomation.com", "brevo"},
	{"mailjet.com", "mailjet"}, {"hubspotemail.net", "hubspot"}, {"hs-send.com", "hubspot"}, {"klaviyomail.com", "klaviyo"},
	{"constantcontact.com", "constantcontact"}, {"rs6.net", "constantcontact"}, {"createsend.com", "campaignmonitor"}, {"cmail19.com", "campaignmonitor"},
	{"cmail20.com", "campaignmonitor"}, {"exacttarget.com", "salesforce"}, {"exct.net", "salesforce"}, {"convertkit.com", "convertkit"},
	{"substack.com", "substack"}, {"beehiiv.com", "beehiiv"}, {"buttondown.email", "buttondown"}, {"mailerlite.com", "mailerlite"},
	{"ml.mailersend.net", "mailersend"}, {"mailersend.net", "mailersend"}, {"customeriomail.com", "customerio"}, {"intercom-mail.com", "intercom"},
}

// ESPName is the display name of a sending service as it is kept in esp:<name>.
func ESPName(slug string) string {
	names := map[string]string{"ses": "Amazon SES", "sendgrid": "SendGrid", "mailgun": "Mailgun", "mailchimp": "Mailchimp", "mandrill": "Mandrill",
		"sparkpost": "SparkPost", "postmark": "Postmark", "brevo": "Brevo", "mailjet": "Mailjet", "hubspot": "HubSpot", "klaviyo": "Klaviyo",
		"constantcontact": "Constant Contact", "campaignmonitor": "Campaign Monitor", "salesforce": "Salesforce", "convertkit": "ConvertKit",
		"substack": "Substack", "beehiiv": "beehiiv", "buttondown": "Buttondown", "mailerlite": "MailerLite", "mailersend": "MailerSend",
		"customerio": "Customer.io", "intercom": "Intercom"}
	if n, ok := names[slug]; ok {
		return n
	}
	return slug
}

// Signals reads the header facts of a message. h is the parsed header (only the fields HeaderFields names are needed), and
// fromDomain the domain of the From address, lower case. The result is sorted and has no duplicates; it is never nil.
func Signals(h textproto.MIMEHeader, fromDomain string) []string {
	out := []string{}
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	unsub := strings.TrimSpace(h.Get("List-Unsubscribe"))
	if unsub != "" {
		add(SigUnsub)
		if strings.TrimSpace(h.Get("List-Unsubscribe-Post")) != "" {
			add(SigUnsubOne)
		}
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "list", "junk":
		add(SigBulk)
	}
	if v := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted"))); v != "" && v != "no" {
		if strings.HasPrefix(v, "auto-replied") {
			add(SigAutoReply)
		} else {
			add(SigAuto)
		}
	}
	if strings.TrimSpace(h.Get("X-Auto-Response-Suppress")) != "" {
		add(SigSuppress)
	}

	// Where the mail came from on the way: the domains of the envelope sender, the Sender header and the unsubscribe link.
	var domains []string
	if rp := strings.TrimSpace(h.Get("Return-Path")); rp != "" {
		if d := domainOfAddress(rp); d != "" {
			domains = append(domains, d)
			if fromDomain != "" && !related(d, fromDomain) {
				add(SigPathOther)
			}
		} else if strings.Contains(rp, "<>") {
			add(SigNullPath)
		}
	}
	if s := strings.TrimSpace(h.Get("Sender")); s != "" {
		if d := domainOfAddress(s); d != "" {
			domains = append(domains, d)
			if fromDomain != "" && !related(d, fromDomain) {
				add(SigSenderOther)
			}
		}
	}
	domains = append(domains, unsubscribeHosts(unsub)...)
	if h.Get("X-Mailgun-Sid") != "" {
		add(SigESPPrefix + "mailgun")
	}
	if h.Get("X-SG-EID") != "" {
		add(SigESPPrefix + "sendgrid")
	}
	if h.Get("X-SES-Outgoing") != "" {
		add(SigESPPrefix + "ses")
	}
	for _, d := range domains {
		for _, e := range espDomains {
			if d == e.suffix || strings.HasSuffix(d, "."+e.suffix) {
				add(SigESPPrefix + e.name)
			}
		}
	}
	slices.Sort(out)
	return out
}

// domainOfAddress returns the lower-case domain of an address written <a@b>, a@b or "Name" <a@b>, or "" for none.
func domainOfAddress(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		s = a.Address
	} else {
		s = strings.Trim(strings.TrimSpace(s), "<>")
	}
	_, d, ok := strings.Cut(s, "@")
	if !ok {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(d))
}

// related reports whether two domains belong together: one is the other, or a subdomain of it.
func related(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a) || registrable(a) == registrable(b)
}

// registrable is the last two labels of a domain, a rough stand-in for the registrable domain that is right for nearly every
// domain this is used on. A wrong answer here only makes one more signal appear or not appear.
func registrable(d string) string {
	p := strings.Split(d, ".")
	if len(p) <= 2 {
		return d
	}
	return strings.Join(p[len(p)-2:], ".")
}

// unsubscribeHosts returns the hosts of the links and mail addresses of a List-Unsubscribe header.
func unsubscribeHosts(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		part = strings.Trim(strings.TrimSpace(part), "<>")
		switch {
		case strings.HasPrefix(strings.ToLower(part), "mailto:"):
			if d := domainOfAddress(part[len("mailto:"):]); d != "" {
				out = append(out, d)
			}
		default:
			if u, err := url.Parse(part); err == nil && u.Hostname() != "" {
				out = append(out, strings.ToLower(u.Hostname()))
			}
		}
	}
	return out
}
