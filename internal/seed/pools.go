package seed

// Content pools for the synthetic corpus. English only (G-37). Every domain uses the reserved
// ".example" or ".test" TLDs, so nothing here can reach a real person or site.

type party struct{ name, addr string }

// counterparties are the people the owner exchanges conversations with. The first is the "VIP":
// a contractor with a long, busy project thread (the Ghent renovation).
type counterparty struct {
	party
	org string
}

var counterparties = []counterparty{
	{party{"Jan Peeters", "jan.peeters@acme.example"}, "Acme NV"},
	{party{"Marie Dubois", "marie@dubois-archi.example"}, "Dubois Architects"},
	{party{"Tom Willems", "tom.willems@mailbox.example"}, ""},
	{party{"Sofie Claes", "sofie.claes@studio-claes.example"}, "Studio Claes"},
	{party{"Lucas Maes", "lucas.maes@uni-gent.example"}, "Ghent University"},
	{party{"Nadia El Amrani", "nadia@elamrani.example"}, "El Amrani Consulting"},
	{party{"Pieter Janssens", "p.janssens@bouwwerken.example"}, "Janssens Bouwwerken"},
	{party{"Anke Verstraeten", "anke@verstraeten.example"}, ""},
	{party{"Dirk Vermeulen", "dirk.vermeulen@fluvius-net.example"}, "Fluvius"},
	{party{"Hannah Goossens", "hannah.goossens@goossens-law.example"}, "Goossens Law"},
	{party{"Wout De Smet", "wout@desmet.example"}, ""},
	{party{"Eline Mertens", "eline.mertens@mertens-tax.example"}, "Mertens Tax Advice"},
	{party{"Karim Benali", "karim.benali@benali.example"}, ""},
	{party{"Lien Hermans", "lien.hermans@hermans-print.example"}, "Hermans Print"},
	{party{"Bram Wouters", "bram.wouters@wouters-it.example"}, "Wouters IT"},
	{party{"Charlotte Jacobs", "c.jacobs@jacobs-vet.example"}, "Jacobs Veterinary"},
}

// projects give conversations and invoices a recurring entity to extract.
var projects = []string{"Ghent renovation", "Garden shed", "Annual accounts", "Website relaunch", "Kitchen extension", "Apartment sale"}

var vendors = []party{
	{"Coolblue", "orders@coolblue.example"},
	{"Proximus", "billing@proximus.example"},
	{"Engie Electrabel", "invoices@engie-electrabel.example"},
	{"Bol.com", "noreply@bol.example"},
	{"IKEA", "receipts@ikea.example"},
	{"Delhaize", "ebon@delhaize.example"},
	{"Telenet", "factuur@telenet.example"},
	{"Brico", "service@brico.example"},
}

var newsletters = []struct {
	party
	listID string
	topics []string
}{
	{party{"The Weekly Digest", "news@weekly-digest.example"}, "weekly-digest.weekly-digest.example", []string{"what shipped this month", "ten links worth your time", "the long read", "reader mail"}},
	{party{"Rustacean Station", "hello@rustacean.example"}, "issues.rustacean.example", []string{"release notes and a deep dive", "an interview with a maintainer", "async in practice"}},
	{party{"Gardening Monthly", "letters@gardening-monthly.example"}, "letters.gardening-monthly.example", []string{"tips for spring", "pruning roses", "what to plant in autumn"}},
	{party{"Vue Weekly", "editor@vue-weekly.example"}, "editor.vue-weekly.example", []string{"what shipped this week", "state management compared", "testing components"}},
	{party{"Ghent City News", "info@stad-gent.example"}, "info.stad-gent.example", []string{"road works in your area", "market days and events", "waste collection calendar"}},
}

var notifiers = []party{
	{"GitHub", "notifications@github.example"},
	{"Authentik", "noreply@sso.franking.test"},
	{"Dovecot Quota", "postmaster@franking.test"},
	{"Calendar", "calendar-noreply@cal.example"},
	{"Bank Alerts", "alerts@bank.example"},
}

var carriers = []party{
	{"NMBS / SNCB", "tickets@nmbs.example"},
	{"Brussels Airlines", "booking@brusselsair.example"},
	{"Booking Desk", "confirm@bookingdesk.example"},
}

var places = []string{"Brussels", "Ghent", "Antwerp", "Leuven", "Bruges", "Lille", "Paris", "Amsterdam", "Berlin", "Lisbon"}

// topic is a conversation type. Subjects and bodies use {placeholders} filled from the entity set.
type topic struct {
	subject string
	opening []string // first message, one is picked
	hasAtt  string   // "", "invoice", "offer", "notes", "figures", "photo"
}

var topics = []topic{
	{"Invoice {inv} for {project}", []string{
		"Please find attached invoice {inv} for the {project}. The total is {amount} including VAT, due on {due}.",
		"Invoice {inv} is attached. The amount of {amount} covers the work up to {due}. Let me know if anything needs changing.",
	}, "invoice"},
	{"Offer {offer} for the {project}", []string{
		"Attached is our offer {offer} for the {project}: {amount} excluding VAT, valid until {due}.",
		"Following our call, here is offer {offer}. It comes to {amount} in total. Can you confirm by {due}?",
	}, "offer"},
	{"Planning for next week", []string{
		"Here is the plan for next week. We start on Monday at 08:00 and the delivery is expected on Wednesday.",
		"Can we move our meeting to Thursday afternoon? The contractor can only be on site after 14:00.",
	}, ""},
	{"Quick question about the contract", []string{
		"Quick question about clause 7 of the contract: does the {amount} include the scaffolding?",
		"I read through the draft contract. Section 4 mentions a penalty of {amount}. Is that intended?",
	}, ""},
	{"Meeting notes {n}", []string{
		"Notes from today's meeting are attached. Main decisions: the budget stays at {amount} and the next review is on {due}.",
		"Summary of today: we agreed on the schedule, and {name} will send the revised figures before {due}.",
	}, "notes"},
	{"Delivery update – week {week}", []string{
		"The delivery for the {project} slips by a week. The new date is {due}. Sorry for the inconvenience.",
		"Good news: the materials arrived early. We can start on {due} instead.",
	}, ""},
	{"Dinner on Friday?", []string{
		"Are you free on Friday evening? We were thinking of the new place near the Graslei, around 19:30.",
		"It has been too long. Dinner on Friday? I can book a table for four.",
	}, ""},
	{"Photos from the weekend", []string{
		"Here are a few photos from the weekend. The garden looks great now.",
		"Finally got the pictures off my camera. Sending the best ones.",
	}, "photo"},
	{"Can you review this draft?", []string{
		"Could you have a look at the attached draft and send comments by {due}? Mostly section 3 needs your eye.",
		"I put the figures in a sheet. Can you check the totals? They should come to {amount}.",
	}, "figures"},
}

// replies are short continuations. {amount}, {due} and friends are filled per conversation.
var replies = []string{
	"Thanks, that works for me.",
	"Sounds good. I will confirm by {due}.",
	"Can you send the revised figures? I still see {amount} in the last version.",
	"I checked with the others and we agree.",
	"One question: does that include VAT?",
	"Perfect, please go ahead.",
	"I will be on site on Thursday, so we can discuss it then.",
	"Attached is what you asked for. Let me know if something is missing.",
	"Sorry for the late reply, it has been a busy week.",
	"That is more than we budgeted. Is there room to negotiate?",
	"Understood. I will update the planning and send it around tomorrow.",
	"Great, thank you. Talk soon.",
}

var openers = []string{"Hi {first},", "Hello {first},", "Dear {first},", "Hi,", "Hey {first},"}
var closers = []string{"Kind regards,", "Best,", "Thanks,", "Regards,", "Cheers,"}
