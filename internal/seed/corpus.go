// Package seed generates a synthetic, deterministic English mailbox and loads it into Dovecot.
// It is development tooling (`frk seed`). The application itself never writes to IMAP (G-03).
package seed

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // Date headers carry real Brussels offsets, including DST
)

// Options controls one user's corpus.
type Options struct {
	Seed   uint64
	User   string // local part, e.g. "alice"
	Domain string // e.g. "franking.test"
	Count  int    // total messages, including the fixed test messages
	// Start and End bound the Date headers. Zero values mean 2012-03-01 to 2026-12-04.
	Start, End time.Time
}

// Message is one rendered message, ready for IMAP APPEND with its original date.
type Message struct {
	Folder    string
	Date      time.Time
	Flags     []string
	MessageID string
	Raw       []byte
}

var brussels = mustLoc("Europe/Brussels")

func mustLoc(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err) // tzdata is embedded
	}
	return l
}

// Folders the corpus uses. INBOX always exists, the rest are created on first use.
var Folders = []string{"INBOX", "Archive", "Sent", "Receipts", "Projects/Ghent", "Projects/Tax"}

type kind int

const (
	kindHuman kind = iota
	kindNewsletter
	kindReceipt
	kindNotification
	kindTravel
	kindTest
)

type attachment struct {
	name  string
	ctype string
	data  []byte
}

// draft is a message before rendering. Everything random is decided here, so rendering is pure.
type draft struct {
	n          int
	date       time.Time
	kind       kind
	from       party
	to, cc     []party
	subject    string
	text, html string
	atts       []attachment
	folder     string
	flags      []string
	inReplyTo  string
	references []string
	extra      [][2]string // additional headers
	answered   bool        // a later message in the thread is from the owner
}

type gen struct {
	o      Options
	r      *rand.Rand
	me     party
	drafts []*draft
	now    time.Time
}

// Generate builds the corpus in memory and emits it oldest first, so UIDs ascend with the date,
// as in a real archive that was loaded in order. Memory use is a few hundred bytes per message
// before rendering, which is fine up to a few hundred thousand messages.
func Generate(o Options, emit func(Message) error) error {
	if o.User == "" || o.Domain == "" {
		return fmt.Errorf("seed: user and domain are required")
	}
	if o.Start.IsZero() {
		o.Start = time.Date(2012, 3, 1, 0, 0, 0, 0, brussels)
	}
	if o.End.IsZero() {
		o.End = time.Date(2026, 12, 4, 18, 0, 0, 0, brussels)
	}
	h := fnv.New64a()
	h.Write([]byte(o.User))
	g := &gen{
		o:   o,
		r:   rand.New(rand.NewPCG(o.Seed, h.Sum64())),
		me:  party{displayName(o.User), o.User + "@" + o.Domain},
		now: o.End,
	}
	g.build()

	sort.SliceStable(g.drafts, func(i, j int) bool { return g.drafts[i].date.Before(g.drafts[j].date) })
	for _, d := range g.drafts {
		raw := g.render(d)
		if err := emit(Message{Folder: d.folder, Date: d.date, Flags: d.flags, MessageID: g.messageID(d.n), Raw: raw}); err != nil {
			return err
		}
	}
	return nil
}

func displayName(user string) string {
	if user == "" {
		return ""
	}
	return strings.ToUpper(user[:1]) + user[1:] + " Example"
}

func (g *gen) messageID(n int) string {
	return fmt.Sprintf("<seed.%s.%06d@%s>", g.o.User, n, g.o.Domain)
}

// ---- random helpers -------------------------------------------------------------------------

func (g *gen) intn(n int) int             { return g.r.IntN(n) }
func (g *gen) chance(p float64) bool      { return g.r.Float64() < p }
func (g *gen) pick(xs []string) string    { return xs[g.intn(len(xs))] }
func (g *gen) between(lo, hi int) int     { return lo + g.intn(hi-lo+1) }
func (g *gen) pickParty(xs []party) party { return xs[g.intn(len(xs))] }

// recency picks a time in [Start, End] biased towards the recent end, like a real mailbox.
func (g *gen) recency() time.Time {
	span := g.o.End.Sub(g.o.Start)
	t := g.o.Start.Add(time.Duration(float64(span) * math.Sqrt(g.r.Float64())))
	return g.atTimeOfDay(t, true)
}

func (g *gen) atTimeOfDay(t time.Time, working bool) time.Time {
	t = t.In(brussels)
	h := g.intn(24)
	if working {
		h = g.between(7, 20)
	}
	t = time.Date(t.Year(), t.Month(), t.Day(), h, g.intn(60), g.intn(60), 0, brussels)
	if t.After(g.o.End) {
		t = g.o.End.Add(-time.Duration(g.between(1, 600)) * time.Minute)
	}
	if t.Before(g.o.Start) {
		t = g.o.Start
	}
	return t
}

// ---- entities -------------------------------------------------------------------------------

type entities struct {
	inv, offer, amount, due, project, name, week, n string
	cents                                           int
}

func (g *gen) entities(at time.Time, first string) entities {
	cents := (g.between(4, 2500) * 10) * 100 // 40 to 25,000 in whole tens
	return entities{
		inv:     fmt.Sprintf("INV-%d-%04d", at.Year(), g.between(1, 9999)),
		offer:   fmt.Sprintf("OFF-%d-%03d", at.Year(), g.between(1, 999)),
		amount:  g.formatEuro(cents),
		cents:   cents,
		due:     at.AddDate(0, 0, g.between(7, 45)).Format("2 January 2006"),
		project: g.pick(projects),
		name:    first,
		week:    fmt.Sprint(func() int { _, w := at.ISOWeek(); return w }()),
		n:       fmt.Sprint(g.between(1, 80)),
	}
}

// formatEuro varies the notation on purpose: extraction has to cope with all of them.
func (g *gen) formatEuro(cents int) string {
	whole, frac := cents/100, cents%100
	switch g.intn(3) {
	case 0: // € 12.480,00
		return fmt.Sprintf("€ %s,%02d", groupDigits(whole, "."), frac)
	case 1: // EUR 12,480.00
		return fmt.Sprintf("EUR %s.%02d", groupDigits(whole, ","), frac)
	default: // €12,480
		return fmt.Sprintf("€%s", groupDigits(whole, ","))
	}
}

func groupDigits(n int, sep string) string {
	s := fmt.Sprint(n)
	var out []string
	for len(s) > 3 {
		out = append([]string{s[len(s)-3:]}, out...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, out...), sep)
}

func (e entities) fill(s string) string {
	return strings.NewReplacer(
		"{inv}", e.inv, "{offer}", e.offer, "{amount}", e.amount, "{due}", e.due,
		"{project}", e.project, "{first}", e.name, "{name}", e.name, "{week}", e.week, "{n}", e.n,
	).Replace(s)
}

// ---- building -------------------------------------------------------------------------------

func (g *gen) add(d *draft) *draft {
	d.n = len(g.drafts) + 1
	d.date = d.date.Truncate(time.Second) // the Date header has no sub-second part, and APPEND must agree
	g.drafts = append(g.drafts, d)
	return d
}

func (g *gen) remaining() int { return g.o.Count - len(g.drafts) }

func (g *gen) build() {
	if g.o.Count >= 60 {
		g.fixedMessages()
	}
	// Spring 2025: a busy project thread with one contractor, so the timeline has a visible cluster.
	burstStart := time.Date(2025, 2, 10, 0, 0, 0, 0, brussels)
	burstEnd := time.Date(2025, 5, 20, 0, 0, 0, 0, brussels)
	if burstStart.After(g.o.Start) && burstEnd.Before(g.o.End) {
		target := len(g.drafts) + g.o.Count*45/1000
		for len(g.drafts) < target && g.remaining() > 0 {
			at := g.atTimeOfDay(burstStart.Add(time.Duration(g.r.Float64()*float64(burstEnd.Sub(burstStart)))), true)
			g.conversation(at, 0, min(target-len(g.drafts), g.remaining()), true)
		}
	}
	// Per event: human conversations are long, so their weight is low to land near 35% of messages.
	for g.remaining() > 0 {
		switch u := g.r.Float64(); {
		case u < 0.12:
			g.conversation(g.recency(), g.between(1, len(counterparties)-1), g.remaining(), false)
		case u < 0.34:
			g.newsletter(g.recency())
		case u < 0.49:
			g.receipt(g.recency())
		case u < 0.87:
			g.notification(g.atTimeOfDay(g.recency(), false))
		default:
			g.travel(g.recency())
		}
	}
	for _, d := range g.drafts {
		g.settle(d)
	}
}

// settle decides the folder and flags once the date and sender are known.
func (g *gen) settle(d *draft) {
	age := g.now.Sub(d.date)
	mine := d.from.addr == g.me.addr
	switch {
	case d.folder != "": // already placed (project mail, fixed messages)
	case mine:
		d.folder = "Sent"
	case d.kind == kindReceipt && g.chance(0.5):
		d.folder = "Receipts"
	case d.kind == kindReceipt && d.date.Year() >= 2024 && g.chance(0.25):
		d.folder = "Projects/Tax"
	case age > 400*24*time.Hour && g.chance(0.45):
		d.folder = "Archive"
	default:
		d.folder = "INBOX"
	}
	if d.flags != nil { // fixed messages choose their own
		return
	}
	var unread bool
	switch {
	case mine:
	case age < 45*24*time.Hour:
		unread = g.chance(0.35)
	default:
		unread = g.chance(0.015)
	}
	if !unread {
		d.flags = append(d.flags, `\Seen`)
	}
	if d.answered {
		d.flags = append(d.flags, `\Answered`)
	}
	if d.kind == kindHuman && !mine && g.chance(0.015) {
		d.flags = append(d.flags, `\Flagged`)
	}
}

// conversation adds a thread of up to max messages starting at `at`. cp indexes `counterparties`.
func (g *gen) conversation(at time.Time, cp, max int, ghent bool) {
	c := counterparties[cp]
	tp := topics[g.intn(len(topics))]
	if ghent {
		tp = topics[g.intn(5)] // the first topics are the project-flavoured ones
	}
	ent := g.entities(at, strings.Fields(c.name)[0])
	if ghent {
		ent.project = "Ghent renovation"
	}
	subject := ent.fill(tp.subject)
	length := min(1+int(math.Pow(g.r.Float64(), 3)*14), max)
	if ghent {
		length = min(1+int(math.Pow(g.r.Float64(), 2)*8), max)
	}

	var thread []*draft
	cur := at
	for i := 0; i < length; i++ {
		if i > 0 {
			cur = cur.Add(time.Duration(g.r.ExpFloat64()*float64(9*time.Hour)) + 10*time.Minute)
			if cur.After(g.o.End) {
				break
			}
		}
		fromMe := (i%2 == 1) != g.chance(0.25) // mostly alternating, with the odd double message
		if i == 0 {
			fromMe = g.chance(0.2)
		}
		d := &draft{kind: kindHuman, date: cur, subject: subject}
		if fromMe {
			d.from, d.to = g.me, []party{c.party}
		} else {
			d.from, d.to = c.party, []party{g.me}
		}
		if i > 0 {
			d.subject = "Re: " + subject
			d.inReplyTo = g.messageID(thread[i-1].n)
			for _, p := range thread {
				d.references = append(d.references, g.messageID(p.n))
			}
		}
		if g.chance(0.08) {
			d.cc = []party{counterparties[g.intn(len(counterparties))].party}
		}
		body := tp.opening[g.intn(len(tp.opening))]
		if i > 0 {
			body = replies[g.intn(len(replies))]
		}
		d.text = g.compose(d.from, c.org, ent, body, thread, i)
		if g.chance(0.5) {
			d.html = htmlFromText(d.text)
		}
		if tp.hasAtt != "" && (i == 0 && g.chance(0.7) || i > 0 && g.chance(0.06)) {
			d.atts = append(d.atts, g.attachmentFor(tp.hasAtt, c, ent, cur))
		}
		if ghent && g.chance(0.6) {
			d.folder = "Projects/Ghent"
		}
		g.add(d)
		if i > 0 && fromMe {
			thread[i-1].answered = true
		}
		thread = append(thread, d)
	}
}

func (g *gen) compose(from party, org string, ent entities, body string, thread []*draft, i int) string {
	first := strings.Fields(from.name)[0]
	other := ent.name
	if from.addr != g.me.addr {
		other = strings.Fields(g.me.name)[0]
	}
	var b strings.Builder
	b.WriteString(strings.NewReplacer("{first}", other).Replace(g.pick(openers)) + "\n\n")
	b.WriteString(ent.fill(body) + "\n\n")
	b.WriteString(g.pick(closers) + "\n" + first + "\n")
	if from.addr != g.me.addr && org != "" {
		b.WriteString("\n-- \n" + from.name + "\n" + org + "\n")
	} else if from.addr == g.me.addr {
		b.WriteString("\n-- \n" + from.name + "\n")
	}
	if i > 0 {
		prev := thread[i-1]
		fmt.Fprintf(&b, "\nOn %s, %s wrote:\n", prev.date.Format("Mon, 2 Jan 2006 at 15:04"), prev.from.name)
		for _, l := range firstLines(prev.text, 7) {
			b.WriteString("> " + l + "\n")
		}
	}
	return b.String()
}

// firstLines returns up to n lines of s, dropping any quoted lines and signature so quotes do not nest forever.
func firstLines(s string, n int) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l == "-- " || strings.HasPrefix(l, "On ") && strings.HasSuffix(l, "wrote:") {
			break
		}
		if strings.HasPrefix(l, ">") {
			continue
		}
		out = append(out, l)
		if len(out) == n {
			break
		}
	}
	return out
}

func (g *gen) newsletter(at time.Time) {
	nl := newsletters[g.intn(len(newsletters))]
	topic := g.pick(nl.topics)
	issue := 1 + int(at.Sub(g.o.Start).Hours()/24/7)
	text := fmt.Sprintf("%s\n\nIn this issue: %s.\n\n* %s\n* %s\n* %s\n\nYou are receiving this because you subscribed.\nUnsubscribe: https://%s/unsubscribe?u=%s\n",
		nl.name, topic, g.pick(headlines), g.pick(headlines), g.pick(headlines), strings.Split(nl.addr, "@")[1], g.o.User)
	d := &draft{
		kind: kindNewsletter, date: at, from: nl.party, to: []party{g.me},
		subject: fmt.Sprintf("Issue #%d: %s", issue, topic),
		text:    text,
		html:    newsletterHTML(nl.name, topic, text, strings.Split(nl.addr, "@")[1], g.o.User),
		extra: [][2]string{
			{"List-Id", fmt.Sprintf("%s <%s>", nl.name, nl.listID)},
			{"List-Unsubscribe", fmt.Sprintf("<https://%s/unsubscribe?u=%s>", strings.Split(nl.addr, "@")[1], g.o.User)},
			{"Precedence", "bulk"},
		},
	}
	g.add(d)
}

var headlines = []string{
	"A release worth your time", "A deep dive into parsing", "Ten tips for a quieter inbox", "Why boring technology wins",
	"The case for small teams", "What we learned from an outage", "A walk through the old town", "Notes on slow cooking",
}

func (g *gen) receipt(at time.Time) {
	v := g.pickParty(vendors)
	ent := g.entities(at, "")
	item := g.pick([]string{"Subscription", "Order", "Monthly statement", "Annual fee", "Replacement parts"})
	lines := []string{
		strings.ToUpper(v.name), "",
		"INVOICE " + ent.inv, "Date: " + at.Format("2 January 2006"), "Customer: " + g.me.name, "",
		fmt.Sprintf("%-28s %s", item, ent.amount), "VAT 21% included", "",
		"Total: " + ent.amount, "Due: " + ent.due, "IBAN BE68 5390 0754 7034",
	}
	d := &draft{
		kind: kindReceipt, date: at, from: v, to: []party{g.me},
		subject: g.pick([]string{"Your order %s is confirmed", "Invoice %s for your subscription", "Payment received – %s", "Your statement %s is ready"}),
		atts:    []attachment{{name: "invoice_" + ent.inv + ".pdf", ctype: "application/pdf", data: textPDF("Invoice "+ent.inv, lines)}},
	}
	d.subject = fmt.Sprintf(d.subject, ent.inv)
	d.text = fmt.Sprintf("Thank you for your purchase from %s.\n\n%s: %s\nInvoice: %s\nTotal: %s\nDue date: %s\n\nThe invoice is attached as a PDF.\n",
		v.name, item, at.Format("2 January 2006"), ent.inv, ent.amount, ent.due)
	d.html = receiptHTML(v.name, item, ent)
	g.add(d)
}

func (g *gen) notification(at time.Time) {
	n := g.pickParty(notifiers)
	d := &draft{kind: kindNotification, date: at, from: n, to: []party{g.me}, extra: [][2]string{{"Auto-Submitted", "auto-generated"}}}
	switch n.name {
	case "GitHub":
		d.subject = fmt.Sprintf("[franking] Build #%d %s", g.between(100, 9000), g.pick([]string{"passed", "failed", "passed"}))
		d.text = "All checks have passed on main.\nView the run: https://github.example/run/" + fmt.Sprint(g.between(1e5, 9e6)) + "\n"
	case "Authentik":
		d.subject = "New sign-in to your account"
		d.text = "A new sign-in from a Firefox browser on macOS was detected.\nIf this was not you, change your password.\n"
	case "Dovecot Quota":
		d.subject = fmt.Sprintf("Your mailbox is at %d%% of its quota", g.between(70, 99))
		d.text = "Your mailbox is nearly full. Please delete old messages.\n"
	case "Calendar":
		d.subject = fmt.Sprintf("Reminder: Event tomorrow at %02d:00", g.between(8, 18))
		d.text = "You have an event tomorrow.\nOpen your calendar for details.\n"
	default:
		d.subject = fmt.Sprintf("Payment of %s received", g.formatEuro(g.between(5, 900)*100))
		d.text = "A payment was credited to your account ending in 7034.\n"
	}
	g.add(d)
}

func (g *gen) travel(at time.Time) {
	c := g.pickParty(carriers)
	from, to := g.pick(places), g.pick(places)
	ref := fmt.Sprintf("%s%d", strings.ToUpper(c.name[:2]), g.between(10000, 99999))
	trip := at.AddDate(0, 0, g.between(3, 60))
	lines := []string{strings.ToUpper(c.name), "E-TICKET " + ref, "", "From: " + from, "To: " + to, "Date: " + trip.Format("2 January 2006") + " 08:12", "Passenger: " + g.me.name}
	d := &draft{
		kind: kindTravel, date: at, from: c, to: []party{g.me},
		subject: fmt.Sprintf("Your tickets for %s → %s on %s", from, to, trip.Format("2 January")),
		text:    fmt.Sprintf("Your e-ticket %s is attached.\n\nJourney: %s to %s on %s.\nPlease be at the platform ten minutes before departure.\n", ref, from, to, trip.Format("2 January 2006")),
		atts:    []attachment{{name: "ticket_" + ref + ".pdf", ctype: "application/pdf", data: textPDF("Ticket "+ref, lines)}},
	}
	g.add(d)
}

func (g *gen) attachmentFor(what string, c counterparty, ent entities, at time.Time) attachment {
	switch what {
	case "invoice":
		org := c.org
		if org == "" {
			org = c.name
		}
		return attachment{"invoice_" + ent.inv + ".pdf", "application/pdf", textPDF("Invoice "+ent.inv, []string{
			org, "", "INVOICE " + ent.inv, "Date: " + at.Format("2 January 2006"), "Project: " + ent.project, "",
			"Work as agreed                " + ent.amount, "", "Total: " + ent.amount, "Due: " + ent.due, "IBAN BE68 5390 0754 7034",
		})}
	case "offer":
		return attachment{"offer_" + ent.offer + ".pdf", "application/pdf", textPDF("Offer "+ent.offer, []string{
			c.org + " - OFFER " + ent.offer, "Project: " + ent.project, "Amount excluding VAT: " + ent.amount, "Valid until: " + ent.due,
		})}
	case "notes":
		return attachment{"meeting-notes-" + ent.n + ".txt", "text/plain; charset=UTF-8", []byte(fmt.Sprintf("Meeting notes %s\nProject: %s\nBudget: %s\nNext review: %s\n", ent.n, ent.project, ent.amount, ent.due))}
	case "figures":
		return attachment{"figures-" + ent.n + ".csv", "text/csv; charset=UTF-8", []byte(fmt.Sprintf("item,amount\nMaterials,%d\nLabour,%d\nTotal,%d\n", ent.cents/200, ent.cents/200, ent.cents/100))}
	default: // a tiny valid PNG, so there is a non-text attachment too
		return attachment{fmt.Sprintf("IMG_%04d.png", g.between(1, 9999)), "image/png", tinyPNG}
	}
}

// tinyPNG is a 1x1 transparent PNG.
var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01,
	0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
	0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}
