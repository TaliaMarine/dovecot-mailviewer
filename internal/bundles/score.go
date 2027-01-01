package bundles

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The scorer (docs/spec/06 §2): a message's facts in, a probability for each bundle and the reasons out. It is a plain sum of
// hand-set weights for each bundle, turned into probabilities with a softmax. It does no I/O, allocates little, and takes a few
// microseconds, so that a whole archive is scored in seconds. Every weight belongs to one named feature with a sentence that says
// it in words, so that the answer to "why is this a newsletter?" is the list of the features that added up.
//
// Version is bumped whenever a weight or a lexicon changes in a way that can change a result. Messages scored by an older
// version are scored again by the job.
const Version = 1

// Unsure is the confidence below which a result needs a second opinion. The AI fallback (P5, 06 §2) would take it from there; until
// then the rules' best answer stands, and the reader shows how sure it is.
const Unsure = 0.8

// Attachment is one attachment of a message, as much as the scorer reads of it.
type Attachment struct {
	Name string
	Mime string
}

// Message is what the scorer knows of a message.
type Message struct {
	FromAddr string // lower case
	FromName string
	Subject  string
	Snippet  string // the start of the text
	ListID   string
	// Signals are the header facts (signals.go). Nil or {unknown}: the headers are not known.
	Signals     []string
	ToCount     int
	CcCount     int
	Threaded    bool // it has In-Reply-To or References: it answers or continues a conversation
	SentByYou   bool // a copy of it is in the Sent folder
	Replies     int  // messages the person sent to the sender's address
	Attachments []Attachment
}

// Result is the answer for one message.
type Result struct {
	Bundle     Bundle
	Confidence float64 // the probability of Bundle, 0 to 1
	// Why are up to three features that drove the result, strongest first, each a short phrase.
	Why []string
	// P is the probability of each bundle, in the order of All. The bundles the scorer never picks have 0.
	P [8]float64
}

// Prob is the probability of one bundle.
func (r Result) Prob(b Bundle) float64 {
	for i, in := range All {
		if in.Bundle == b {
			return r.P[i]
		}
	}
	return 0
}

// index of each bundle in All, and so in Result.P.
const (
	iHuman = iota
	iNews
	iReceipt
	iNotif
	iOutreach
	iSecurity
	iCalendar
	iPersonal
	nBundles
)

// prior is what each bundle starts with before any feature: mail with nothing to go on is most likely a person writing.
var prior = [nBundles]float64{iHuman: 0.3}

type contrib struct {
	b   int
	w   float64
	why string
}

// card collects the features that fired, for one message.
type card struct {
	s [nBundles]float64
	n int
	c [48]contrib
}

func (k *card) add(b int, w float64, why string) {
	k.s[b] += w
	if k.n < len(k.c) {
		k.c[k.n] = contrib{b, w, why}
		k.n++
	}
}

// Score scores one message.
func Score(m *Message) Result {
	var k card
	for i := range k.s {
		k.s[i] = prior[i]
	}
	subject := strings.ToLower(m.Subject)
	snippet := strings.ToLower(m.Snippet)
	sig := sigSet(m.Signals)
	local, domain, _ := strings.Cut(m.FromAddr, "@")
	known := sig.read && !sig.unknown // the headers were read and said what they say
	saas, saasName := matchSaaS(domain)

	// Sent by you, and what you have written to this address before.
	if m.SentByYou {
		k.add(iHuman, 8, "you sent it")
	}
	if m.Replies > 0 {
		k.add(iHuman, 3.5, timesText(m.Replies))
		if m.Replies >= 3 {
			k.add(iHuman, 0.5, timesText(m.Replies))
		}
		k.add(iOutreach, -2, "you have written to this sender")
		k.add(iNews, -0.5, "you have written to this sender")
		k.add(iNotif, -0.5, "you have written to this sender")
	}

	// Newsletters: mailing list and bulk headers. A notification service adds list headers to its own mail, so next to a known
	// service they count for less.
	listW := 1.0
	if saas {
		listW = 0.4
	}
	if sig.has[SigUnsub] {
		k.add(iNews, 3.5*listW, "List-Unsubscribe header")
		if sig.has[SigUnsubOne] {
			k.add(iNews, 0.5*listW, "one-click unsubscribe")
		}
	}
	if m.ListID != "" {
		k.add(iNews, 2.5*listW, "List-Id header (mailing list)")
	}
	if sig.has[SigBulk] {
		k.add(iNews, 2.5*listW, "Precedence: bulk")
	}
	for _, s := range m.Signals {
		if slug, ok := strings.CutPrefix(s, SigESPPrefix); ok {
			k.add(iNews, 1.0, "sent through "+ESPName(slug))
			k.add(iNotif, 0.5, "sent through "+ESPName(slug))
			k.add(iReceipt, 0.4, "sent through "+ESPName(slug))
			break
		}
	}
	if w, ok := firstWord(local, newsletterSenders); ok {
		k.add(iNews, 1.0, "the sender is called "+w)
	}
	if w, ok := firstWord(subject, newsletterSubject); ok {
		k.add(iNews, 1.0, "“"+w+"” in the subject")
	}
	if strings.Contains(snippet, "unsubscribe") || strings.Contains(snippet, "afmelden") || strings.Contains(snippet, "désinscri") {
		k.add(iNews, 1.0, "the text offers to unsubscribe")
	}

	// Notifications.
	if sig.has[SigAuto] {
		k.add(iNotif, 3.0, "Auto-Submitted header")
	}
	if sig.has[SigAutoReply] {
		k.add(iNotif, 2.5, "an automatic reply")
	}
	if noReply(local) {
		k.add(iNotif, 2.5, "no-reply sender")
	} else if notifySender(local) {
		k.add(iNotif, 2.0, "the sender is called "+local)
	}
	if saas {
		k.add(iNotif, 3.5, saasName+" sends notifications")
	}
	if sig.has[SigSuppress] {
		k.add(iNotif, 1.0, "X-Auto-Response-Suppress header")
	}
	if sig.has[SigNullPath] {
		k.add(iNotif, 2.0, "empty Return-Path")
	}
	if w, ok := firstWord(subject, notifSubject); ok {
		k.add(iNotif, 1.2, "“"+w+"” in the subject")
	}
	if sig.has[SigPathOther] || sig.has[SigSenderOther] {
		k.add(iNews, 0.4, "sent on behalf of another domain")
		k.add(iNotif, 0.4, "sent on behalf of another domain")
	}

	// Receipts and invoices.
	lexHit := false
	if w, ok := firstWord(subject, receiptWords); ok {
		k.add(iReceipt, 3.2, "“"+w+"” in the subject")
		lexHit = true
	}
	for _, a := range m.Attachments {
		if w, ok := firstWord(strings.ToLower(a.Name), attachmentReceiptWords); ok {
			k.add(iReceipt, 2.8, "an attachment named “"+w+"”")
			lexHit = true
			break
		}
	}
	if !lexHit {
		if w, ok := firstWord(snippet, receiptWords); ok {
			k.add(iReceipt, 1.2, "“"+w+"” in the text")
			lexHit = true
		}
	}
	if hasPDF(m.Attachments) {
		if lexHit {
			k.add(iReceipt, 1.0, "a PDF attached")
		} else {
			k.add(iReceipt, 0.3, "a PDF attached")
		}
	}
	if amountRE.MatchString(subject) || amountRE.MatchString(snippet) {
		k.add(iReceipt, 1.2, "an amount of money")
	}

	// Security.
	if w, ok := firstWord(subject, securityWords); ok {
		k.add(iSecurity, 7.5, "“"+w+"” in the subject")
	} else if w, ok := firstWord(snippet, securityWords); ok {
		k.add(iSecurity, 2.5, "“"+w+"” in the text")
	}
	if (strings.Contains(subject, "code") || strings.Contains(snippet, "code") || strings.Contains(snippet, "pin")) && codeRE.MatchString(subject+" "+snippet) {
		k.add(iSecurity, 1.5, "a numeric code")
	}
	if local == "security" || strings.HasPrefix(local, "security-") || strings.HasPrefix(local, "account-security") || strings.Contains(local, "accountprotection") {
		k.add(iSecurity, 1.5, "the sender is called "+local)
	}

	// Calendar.
	if sig.has[SigCalendar] {
		k.add(iCalendar, 4.5, "a calendar invitation (text/calendar)")
	} else {
		for _, a := range m.Attachments {
			n := strings.ToLower(a.Name)
			if strings.HasSuffix(n, ".ics") || strings.Contains(strings.ToLower(a.Mime), "calendar") {
				k.add(iCalendar, 4.5, "an .ics attachment")
				break
			}
		}
	}
	if w, ok := firstPrefix(subject, calendarSubject); ok {
		k.add(iCalendar, 2.5, "“"+w+"” in the subject")
	}

	// Outreach.
	if w, ok := firstWord(subject, salesWords); ok {
		k.add(iOutreach, 2.0, "“"+w+"” in the subject")
	}
	if w, ok := firstWord(snippet, salesSnippetWords); ok {
		k.add(iOutreach, 1.5, "“"+w+"” in the text")
	}
	if k.s[iOutreach] >= 1.5 && m.Replies == 0 && !m.Threaded && !m.SentByYou && !strings.HasPrefix(subject, "re:") {
		k.add(iOutreach, 0.6, "first contact: no earlier conversation")
	}

	// Human: a person writing to you, with nothing automatic about it.
	machine := sig.machine || m.ListID != "" || saas || noReply(local) || notifySender(local)
	if known && !machine {
		k.add(iHuman, 1.0, "no list or automatic headers")
	}
	if m.Threaded || strings.HasPrefix(subject, "re:") || strings.HasPrefix(subject, "aw:") || strings.HasPrefix(subject, "sv:") {
		k.add(iHuman, 1.0, "part of a conversation")
	}
	if n := m.ToCount + m.CcCount; n >= 1 && n <= 2 && !machine {
		k.add(iHuman, 0.8, "addressed to only a few people")
	} else if n >= 10 {
		k.add(iHuman, -1.0, "sent to many people")
	}
	if !machine && looksLikePerson(m.FromName) {
		k.add(iHuman, 0.4, "the sender has a personal name")
	}

	// Never having written to a sender supports the bundles of mail people do not answer, but only next to other evidence: on its
	// own it says nothing.
	if m.Replies == 0 && !m.SentByYou {
		for _, b := range [...]int{iNews, iNotif, iOutreach} {
			if k.s[b]-prior[b] >= 1.0 {
				k.add(b, 0.5, "you never replied to this sender")
			}
		}
	}
	return k.result()
}

// result turns the collected scores into probabilities, picks the top bundle and words the reasons.
func (k *card) result() Result {
	var r Result
	// Personal is never scored: only a correction puts mail there.
	top, sum := iHuman, 0.0
	var e [nBundles]float64
	mx := math.Inf(-1)
	for i := range nBundles {
		if i != iPersonal && k.s[i] > mx {
			mx = k.s[i]
		}
	}
	for i := range nBundles {
		if i == iPersonal {
			continue
		}
		e[i] = math.Exp(k.s[i] - mx)
		sum += e[i]
	}
	for i := range nBundles {
		if i == iPersonal {
			continue
		}
		r.P[i] = e[i] / sum
		if r.P[i] > r.P[top] {
			top = i
		}
	}
	r.Bundle = All[top].Bundle
	r.Confidence = r.P[top]
	// The reasons: the winner's features, strongest first, each said once.
	var own []contrib
	for _, c := range k.c[:k.n] {
		if c.b == top && c.w > 0 {
			own = append(own, c)
		}
	}
	slices.SortStableFunc(own, func(a, b contrib) int {
		switch {
		case a.w > b.w:
			return -1
		case a.w < b.w:
			return 1
		}
		return 0
	})
	for _, c := range own {
		if len(r.Why) == 3 {
			break
		}
		if !slices.Contains(r.Why, c.why) {
			r.Why = append(r.Why, c.why)
		}
	}
	if len(r.Why) == 0 {
		r.Why = []string{"nothing in it points anywhere in particular"}
	}
	return r
}

func timesText(n int) string {
	if n == 1 {
		return "you wrote to this sender once"
	}
	return fmt.Sprintf("you wrote to this sender %d times", n)
}

// signalSet is the header signals in a form that is quick to ask.
type signalSet struct {
	has     map[string]bool
	machine bool // any sign of a list, a service or a machine
	unknown bool
	read    bool // the headers were read
}

func sigSet(sigs []string) signalSet {
	s := signalSet{has: make(map[string]bool, len(sigs))}
	s.read = sigs != nil
	for _, x := range sigs {
		s.has[x] = true
		switch {
		case x == SigUnknown:
			s.unknown = true
		case x == SigUnsub, x == SigBulk, x == SigAuto, x == SigAutoReply, x == SigSuppress, x == SigNullPath, strings.HasPrefix(x, SigESPPrefix):
			s.machine = true
		}
	}
	return s
}

// firstWord returns the first of the words that is in s as a word (it may have a longer ending: invoice, invoices). Words
// with a space are phrases.
func firstWord(s string, words []string) (string, bool) {
	for _, w := range words {
		if containsWord(s, w) {
			return w, true
		}
	}
	return "", false
}

// firstPrefix returns the first of the prefixes that s starts with.
func firstPrefix(s string, prefixes []string) (string, bool) {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return strings.TrimSuffix(p, ":"), true
		}
	}
	return "", false
}

// containsWord reports whether w is in s beginning at a word boundary, so that "facture" is not found in "manufacture". The end
// may run on ("invoices", "factuurnummer").
func containsWord(s, w string) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return false
		}
		i += from
		if i == 0 {
			return true
		}
		if r, _ := utf8.DecodeLastRuneInString(s[:i]); !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
		from = i + 1
		if from >= len(s) {
			return false
		}
	}
}

func hasPDF(atts []Attachment) bool {
	for _, a := range atts {
		if strings.EqualFold(a.Mime, "application/pdf") || strings.HasSuffix(strings.ToLower(a.Name), ".pdf") {
			return true
		}
	}
	return false
}

var (
	noReplyRE = regexp.MustCompile(`(^|[-_.+])(no[-_.]?reply|do[-_.]?not[-_.]?reply|donotreply|nobody)([-_.+]|\d|$)`)
	amountRE  = regexp.MustCompile(`[€$£]\s?\d[\d.,]*|\d[\d.,]*\s?(?:€|\$|£|eur\b|euro|usd\b|gbp\b)|\b(?:eur|usd|gbp)\s?\d[\d.,]*`)
	codeRE    = regexp.MustCompile(`\b\d{4,8}\b|\b\d{3}[- ]\d{3}\b`)
)

func noReply(local string) bool { return noReplyRE.MatchString(local) }

// notifySender reports whether the part before the @ is one that only machines write from.
func notifySender(local string) bool {
	switch local {
	case "notification", "notifications", "notify", "alert", "alerts", "mailer-daemon", "postmaster", "bounce", "bounces", "automated", "system",
		"auto-confirm", "autoconfirm", "auto-reply", "autoreply", "mailer", "robot", "bot", "support-noreply":
		return true
	}
	return strings.HasPrefix(local, "notifications-") || strings.HasPrefix(local, "notification-") || strings.HasPrefix(local, "bounce+") ||
		strings.HasPrefix(local, "bounces+") || strings.HasPrefix(local, "alerts-")
}

// looksLikePerson reports whether a display name reads as a person's: two to four words, each a capitalised word, none of them a
// word that companies and departments use.
func looksLikePerson(name string) bool {
	f := strings.Fields(name)
	if len(f) < 2 || len(f) > 4 {
		return false
	}
	for _, w := range f {
		r, _ := utf8.DecodeRuneInString(w)
		if !unicode.IsUpper(r) {
			return false
		}
		for _, c := range w {
			if unicode.IsDigit(c) || c == '@' || c == '&' {
				return false
			}
		}
		if slices.Contains(nonPersonWords, strings.ToLower(strings.Trim(w, ".,"))) {
			return false
		}
	}
	return true
}

var nonPersonWords = []string{"team", "support", "service", "services", "no-reply", "noreply", "notifications", "billing", "sales", "info", "news", "newsletter",
	"customer", "care", "help", "admin", "security", "accounts", "account", "orders", "order", "mail", "the", "group", "inc", "ltd", "bv", "nv", "gmbh", "llc", "co"}

// matchSaaS reports whether a sender's domain belongs to a service that sends notifications, and its name.
func matchSaaS(domain string) (bool, string) {
	if domain == "" {
		return false, ""
	}
	for _, s := range saasDomains {
		if domain == s.domain || strings.HasSuffix(domain, "."+s.domain) {
			return true, s.name
		}
	}
	return false, ""
}

// saasDomains is the small built-in list of services that notify (06 §2: "SaaS domains (GitHub, Jira…)").
var saasDomains = []struct{ domain, name string }{
	{"github.com", "GitHub"}, {"gitlab.com", "GitLab"}, {"bitbucket.org", "Bitbucket"}, {"atlassian.net", "Atlassian"}, {"atlassian.com", "Atlassian"},
	{"jira.com", "Jira"}, {"slack.com", "Slack"}, {"notion.so", "Notion"}, {"makenotion.com", "Notion"}, {"linear.app", "Linear"}, {"figma.com", "Figma"},
	{"trello.com", "Trello"}, {"asana.com", "Asana"}, {"monday.com", "monday.com"}, {"sentry.io", "Sentry"}, {"vercel.com", "Vercel"}, {"netlify.com", "Netlify"},
	{"heroku.com", "Heroku"}, {"digitalocean.com", "DigitalOcean"}, {"cloudflare.com", "Cloudflare"}, {"docker.com", "Docker"}, {"npmjs.com", "npm"},
	{"pagerduty.com", "PagerDuty"}, {"datadoghq.com", "Datadog"}, {"zoom.us", "Zoom"}, {"dropbox.com", "Dropbox"}, {"docs.google.com", "Google Docs"},
	{"accounts.google.com", "Google"}, {"facebookmail.com", "Facebook"}, {"linkedin.com", "LinkedIn"}, {"twitter.com", "Twitter"}, {"x.com", "X"},
	{"discord.com", "Discord"}, {"redditmail.com", "Reddit"}, {"twilio.com", "Twilio"}, {"paypal.com", "PayPal"}, {"stripe.com", "Stripe"},
	{"teams.microsoft.com", "Microsoft Teams"}, {"accountprotection.microsoft.com", "Microsoft"}, {"microsoftonline.com", "Microsoft"}, {"apple.com", "Apple"},
	{"uber.com", "Uber"}, {"airbnb.com", "Airbnb"}, {"calendly.com", "Calendly"}, {"eventbrite.com", "Eventbrite"},
}

// The lexicons. Words are lower case and matched at the start of a word, in the subject and the start of the text. They are the
// languages of the archive this was built for (English, Dutch, French, German) and nothing more: a word in another language
// simply scores nothing.
var (
	receiptWords = []string{"invoice", "receipt", "factuur", "facturen", "facture", "rechnung", "quittung", "reçu", "kassabon", "betaalbewijs", "creditnota",
		"credit note", "order confirmation", "orderbevestiging", "bestelbevestiging", "bevestiging van uw bestelling", "bevestiging van je bestelling",
		"confirmation de commande", "bestellbestätigung", "your order", "uw bestelling", "je bestelling", "votre commande", "payment received",
		"payment confirmation", "booking confirmation", "your booking", "your tickets", "reservering", "réservation", "buchungsbestätigung", "betaling ontvangen", "betalingsbevestiging", "paiement reçu", "zahlungsbestätigung", "your payment", "subscription renewal"}
	attachmentReceiptWords = []string{"invoice", "factuur", "facture", "rechnung", "receipt", "quittung", "reçu", "bon de commande", "credit note", "creditnota", "avoir"}
	securityWords          = []string{"verification code", "security code", "verify your", "one-time", "one time code", "one-time code", "password reset", "reset your password",
		"reset password", "forgot your password", "new sign-in", "new login", "sign-in attempt", "sign in attempt", "login alert", "login attempt",
		"suspicious", "unusual activity", "unusual sign", "two-factor", "two factor", "2-step", "2fa", "confirm your email", "confirm your account",
		"security alert", "security notice", "account security", "was this you", "wachtwoord", "verificatiecode", "beveiligingscode", "beveiligingsmelding",
		"inlogcode", "nieuwe aanmelding", "code de vérification", "code de verification", "mot de passe", "nouvelle connexion", "connexion suspecte",
		"sicherheitscode", "bestätigungscode", "passwort zurücksetzen", "neue anmeldung", "your code is", "use this code", "login code", "sign-in code"}
	newsletterSenders = []string{"newsletter", "news", "updates", "update", "marketing", "mailing", "mailings", "digest", "press", "deals", "offers", "promo", "promotions"}
	newsletterSubject = []string{"newsletter", "nieuwsbrief", "infolettre", "weekly digest", "daily digest", "weekly roundup", "roundup", "this week in", "% off", "sale ends", "new arrivals"}
	notifSubject      = []string{"commented on", "mentioned you", "assigned you", "pull request", "build failed", "build passed", "pipeline", "has been shipped",
		"your package", "out of office", "automatic reply", "automatisch antwoord", "abwesenheit", "reminder:", "delivery status"}
	calendarSubject = []string{"invitation:", "updated invitation", "accepted:", "declined:", "tentatively accepted", "canceled event", "cancelled event", "uitnodiging:", "invitation à", "einladung:"}
	salesWords      = []string{"quick question", "partnership", "collaboration", "demo", "schedule a call", "book a call", "15 minutes", "15-minute", "following up", "follow up",
		"follow-up", "just checking in", "touching base", "boost your", "grow your", "increase your", "lead generation", "our services", "opportunity", "proposal",
		"worth a chat", "reaching out", "free audit", "seo ", "case study", "introduction", "introducing"}
	salesSnippetWords = []string{"reaching out", "i came across", "i noticed your", "would love to connect", "hop on a call", "jump on a call", "schedule a call", "book a call",
		"let me know if you're interested", "are you the right person", "our team helps", "we help companies", "free trial", "15 minutes", "quick call"}
)
