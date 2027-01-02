# The search language

> Every word, operator and field you can type in the search bar, with a worked example and what it finds.

You type a search into the bar at the top and press **Enter**. Franking searches its index of your whole archive (every folder it has read) and lists the best matches first. A search can be as simple as one word, or a precise recipe of people, dates, folders, tags and attachments.

Every example on this page is written so that you can **Copy** it or press **Try it** to run it on your own mail. Your mail is different from the examples, so replace names such as `acme` with your own.

## The basics: words, phrases, stars

Type words and every word must be found, in any order. Each word is looked for in the **subject**, the **people** (names and addresses of the sender and recipients), the **body** and the **text of attachments**, all at once. Matches in the subject rank highest, then people, then body, then attachments.

```query
invoice
budget review
```

The second example finds messages that contain both *budget* and *review* somewhere, not necessarily next to each other.

**Phrases.** Put words in double quotes to find them together, in this order:

```query
"annual report"
"goede morgen"
"à votre disposition"
```

**Stars.** A word ending in `*` matches every word that *starts* with it:

```query
invoice*
4471*
```

`invoice*` finds invoice, invoices, invoiced and invoicing. `4471*` finds the reference numbers 4471, 44712 and 4471-A. A star needs at least one letter or digit before it.

**Case and accents do not matter.** `Café`, `cafe` and `CAFÉ` are the same search.

## Three languages at once

Your archive is in Dutch, French and English, so each word is matched in all three languages at once. Franking knows that *invoice* and *invoices* belong together in English, *factuur* and *facturen* in Dutch, and *facture* and *factures* in French, without you choosing a language.

```query
factuur
facture
rapport
```

On top of that, a plain word of **five letters or more** also finds longer words that begin with it. That joins forms that no dictionary rule connects, such as *plaats* and *plaatsen*. The exact matches are listed first and these extra ones follow them.

Things to know:

- Words shorter than five letters, and anything with digits in it (`4471`, `2025`), are matched exactly. Use a star (`4471*`) when you want the start of a number.
- A quoted phrase is matched as written, with the stemming of the three languages, but without the extra start-of-word matching.
- There is no spelling correction. If a word finds nothing, try the star form, or fewer words.

## Leaving things out, OR, and parentheses

A minus sign in front of a word, a phrase or any field leaves matching messages **out**. It must touch what it negates, with no space after it:

```query
invoice -reminder
invoice -"second reminder"
from:acme -has:attachment
-in:sent budget
```

**OR** (written in capitals) finds messages that match either side:

```query
invoice OR receipt
from:alice OR from:bob
```

Lower case `or` is just an ordinary word, and so is `and`. You may also write `AND` in capitals, but it is never needed: a space already means "and".

**OR binds tighter than the space.** This means `budget invoice OR receipt` reads as *budget AND (invoice OR receipt)*. Use parentheses whenever you want to be explicit, or to group several terms:

```query
budget (invoice OR receipt)
(from:alice OR from:bob) has:attachment newer:1y
-(from:newsletter OR from:notifications)
```

A search can be at most **500 characters** long.

## Fields: searching one thing only

A field is a name, a colon and a value, with no space: `from:alice`. If the value has spaces, put it in quotes: `tag:"Clients/Acme Corp"`. Field names do not care about capitals. All fields can be combined, negated with `-`, and used inside parentheses.

### People

| Field | Finds messages where… |
|---|---|
| `from:` | the sender's name or address contains the value |
| `to:` | a "To" recipient's name or address contains it |
| `cc:` | a "Cc" recipient matches |
| `participant:` | the person is the sender, a "To" or a "Cc" recipient |

A value with an `@` in the middle is a **whole address**, exactly. A value starting with `@` is a **whole domain**. Anything else is a part of a name or address.

```query
from:alice
from:alice@example.org
from:@acme.example
to:bob cc:carol
participant:jan.peeters
```

- `from:alice` finds "Alice Martin", `alice@…`, and also `malice@…`, because it is a part-of-text match. Use the full address when you need precision.
- `from:@acme.example` finds everybody at that company and nothing at `notacme.example`.
- `participant:` is the broadest: a conversation with that person in any role. `bcc:` is not available: a received message does not show who was in the hidden copy.

As you type `from:`, `to:`, `cc:` or `in:` the bar offers matching names and folders with counts; press `Tab` or `Enter` to take one.

### Subject, body, and other text fields

| Field | Finds |
|---|---|
| `subject:` | the value appears in the subject line (a part of text, not stemmed) |
| `body:` | the value appears in the message body text |
| `list:` | the mailing list identifier contains the value |
| `note:` | one of *your* notes on the message contains the value |

```query
subject:invoice
subject:"Re: meeting"
body:"wire transfer"
list:github
note:refund
```

These fields are literal text matches. `subject:invoice` also finds "Invoices" (it is a part of the subject), but it does **not** know that *facture* is French for invoice. For that, use a bare word, which uses the three languages.

### Folders: `in:`

| Value | Meaning |
|---|---|
| a folder name, such as `INBOX` | that folder only. Not case sensitive; use quotes for names with spaces or slashes |
| `sent`, `archive`, `trash`, `junk`, `drafts`, `flagged`, `all` | the folder of that kind, however your server names it |
| `any` | no restriction (the default: every indexed folder) |
| `ignored` | only mail you have chosen to hide (see [Organizing](organizing.md)) |

```query
in:INBOX invoice
in:"Projects/Q4" budget
in:sent from:me@example.org
in:archive has:pdf
-in:sent newer:7d
```

When a message sits in several folders, Franking shows one copy: the one in the folder your search names, else the one in the inbox, else the newest.

### States: `is:`

| Value | Meaning |
|---|---|
| `read`, `unread` | read or not **in Franking** (the mail server's own "seen" flag is never used or changed) |
| `flagged`, `answered`, `draft` | the flags your mail server holds for the message |
| `vip` | the sender is one of your VIPs |
| `awaiting-reply` | you asked something and nobody has answered yet (see below) |
| `unanswered-by-me` | somebody asked you something and you have not replied (see below) |
| `ignored` | hidden mail (same as `in:ignored`) |

```query
is:unread from:@acme.example
is:flagged newer:30d
is:vip newer:7d
is:answered -is:flagged
```

### Has: `has:`

| Value | Meaning |
|---|---|
| `attachment` | the message has at least one attachment |
| `pdf`, `image`, `docx`, `xlsx` | it has an attachment of that kind (by file type or by file extension) |
| `note`, `case`, `tag` | it has a note, is in a case, or carries at least one tag |

```query
has:attachment
has:pdf invoice
has:xlsx from:@accountant.example
has:image -has:pdf
has:tag
-has:tag newer:30d
```

`-has:tag newer:30d` is a handy one: the mail of the last month that you have not tagged yet.

### Tags, cases, lenses, bundles

| Field | Finds |
|---|---|
| `tag:Name` | messages carrying that tag (name not case sensitive) |
| `tag:Clients/*` | the tag `Clients` **and every tag below it** (`Clients/Acme`, `Clients/Acme/Invoices`…) |
| `case:Name` | messages in that case |
| `lens:Name` | whatever your saved lens of that name finds (see [Filters and facets](filters-and-facets.md)) |
| `bundle:name` | messages sorted into that bundle |
| `thread:number` | every message of one conversation (the reader's "Show the conversation" uses it) |

```query
tag:Invoices
tag:Clients/*
tag:"Clients/Acme Corp/Invoices"
-tag:Clients/* from:@acme.example
case:"Tax 2025"
lens:VIP newer:14d
lens:"Work" has:pdf
lens:Invoices -tag:paid
bundle:receipts
bundle:newsletters older:1y
thread:1234
```

The lens examples assume lenses called VIP, Work and Invoices: use the names of your own lenses (a name that does not exist is refused with "no lens is called that").

Bundles are `human`, `newsletters`, `receipts` (also `invoices`), `notifications`, `outreach`, `security`, `calendar` and `personal`. A lens can use another lens; a lens that ends up using itself is refused with the chain that loops.

`tag:Clients` alone finds only messages tagged exactly `Clients`. Add `/*` to include everything below it.

### Dates

All dates are read as **the day the message arrived**, in UTC. Write them as `2025-03-01`, `2025-03` (a month) or `2025` (a year).

| Field | Meaning |
|---|---|
| `after:2025-03-01` | arrived on or after that day (`after:2025-03` means from 1 March) |
| `before:2025-06-30` | arrived before that day |
| `date:2025-03` | arrived within that day, month or year |
| `newer:30d` | within the last 30 days (units: `d` days, `w` weeks, `m` months, `y` years) |
| `older:2y` | more than two years ago |

```query
after:2025-03-01 before:2025-04-01
date:2025
date:2025-03
newer:2w invoice
older:5y has:attachment
```

Clicking a bar of the timeline puts `date:yyyy-mm` in your search (replacing any other date terms), and clicking the same bar again takes it away.

### Sizes and attachments

| Field | Meaning |
|---|---|
| `size:>5MB` | the whole message is bigger than 5 megabytes. Use `>`, `<`, `>=` or `<=`. Units `KB`, `MB`, `GB`; a bare number is bytes |
| `att:>3` | the message has more than three attachments (also `att:0`, `att:>=2`) |
| `ext:pdf` | an attachment has this file extension (no dot needed) |
| `mime:image/*` | an attachment has this type; `*` matches any subtype |
| `filename:` | an attachment's file name; use `*` for any run of characters and `?` for one |
| `attachment:word` | the word is **inside an attachment** (its text, or its name), and nowhere else is looked at. Use `attachment:"a phrase"` for words in order, and `attachment:plum*` for a beginning |

```query
size:>10MB
size:<50KB has:attachment
att:>=4
ext:xlsx from:@accountant.example
mime:image/*
mime:application/pdf newer:1y
filename:invoice*.pdf
filename:"annual report"
has:attachment -ext:pdf
```

Searching **inside** attachments only:

```query
attachment:insurance
attachment:"wire transfer" date:2025
has:pdf attachment:invoice
attachment:plumb* -attachment:draft
```

A `filename:` without `*` or `?` matches part of the name, so `filename:invoice` finds `invoice-2025-03.pdf` and `my invoices.zip`.

Bare words also look inside the **text of attachments** (PDFs, Word and Excel files, text files and scanned pages that could be read), together with the subject, the people and the body. Those matches rank lowest, so a word in the subject comes first. To look **only** inside attachments, write `attachment:word`: `insurance` finds a mail that says it anywhere; `attachment:insurance` finds only mail with an attachment that says it (or is named so). In the Attachments shelf and the Files place, `attachment:insurance` lists just the files that contain the word, not their sibling attachments. Unreadable or very large attachments simply have no text. Scanned documents are read by OCR where possible; see [Troubleshooting](troubleshooting.md).

### Follow-up: `awaiting:` and `unanswered:`

These two look at whole conversations, not words:

- **`is:awaiting-reply`** finds messages that *you sent*, that ask something (a line ending in a question mark), where nobody has written back in the conversation for **3 days** or more. Drafts, trash and junk are ignored.
- **`is:unanswered-by-me`** finds messages that *someone sent to you* directly (you are in "To") that ask something, where you have never written afterwards. Mailing lists and "no-reply" senders are left out.

Add an age to change the waiting time: `awaiting:1w` is "waiting at least a week", `unanswered:1m` is "unanswered for at least a month". Ages use `d`, `w`, `m`, `y`.

```query
is:awaiting-reply
awaiting:1w
awaiting:2w to:@acme.example
is:unanswered-by-me
unanswered:1m
unanswered:1w -from:@newsletter.example
```

Franking knows "you" from the address you signed in with and from the addresses that appear as senders in your sent folder, which also finds your aliases. If your sent folder is not indexed yet, these searches find little; see [Troubleshooting](troubleshooting.md).

## Worked recipes

**Invoices from last year with a PDF**

```query
invoice has:pdf date:2026
(invoice OR factuur OR facture) has:pdf date:2026
bundle:receipts has:pdf date:2026
```

**Everything from a company that I never answered**

```query
from:@acme.example is:unanswered-by-me
from:@acme.example -is:answered
```

The first is the careful one: a question from them that you never replied to. The second uses your mail server's "answered" flag, which only exists for replies made from the mail program that set it.

**What I am still waiting for, oldest first thing to chase**

```query
is:awaiting-reply older:1w
```

**Big attachments in the last two years, to clean up an export**

```query
has:attachment size:>10MB newer:2y
```

**Mail from a client that I have not filed yet**

```query
from:@client.example -has:tag -has:case
tag:Clients/* -has:case
```

**All the mail of one conversation and then who else took part**

```query
thread:1234
```

**A quiet look at the newsletters I never open**

```query
bundle:newsletters is:unread older:3m
```

**Contracts in any of my three languages**

```query
contract OR contrat OR overeenkomst
```

## What is refused, and what to use instead

A few fields are part of the language's design but are **not available yet**. Franking tells you so with a message rather than returning an empty result that looks like "nothing found":

| Field | What to use today |
|---|---|
| `bcc:` | nothing: received mail does not list the hidden recipients |
| `cat:`, `taxonomy:` | `bundle:` for the kind of mail, and your own tags |
| `entity:`, `amount:`, `currency:` | a quoted phrase, such as `"EUR 1,250"`, or `"1250.00"` |
| `lang:` | words in that language, since all three are searched together |
| `near:`, `like:` | a quoted phrase, or several words |
| `dkim:` | nothing yet |

Other errors you may see. The message appears under the search bar, ending with the position of the problem:

```query-error
from:
(invoice OR receipt
invoice OR
invoice)
"open quote
size:5MB
newer:soon
after:yesterday
has:music
bundle:spam
lens:NoSuchLens
nosuchfield:value
```

| You wrote | The message says | Fix |
|---|---|---|
| `from:` | the field from needs a value after the colon (character 1) | add the value: `from:alice` |
| `(invoice OR receipt` | this '(' is never closed (character 1) | add the `)` |
| `invoice)` | there is a ')' with no '(' before it (character 8) | remove it, or add the `(` |
| `invoice OR` | a search term is missing at the end (character 11) | finish the OR, or remove it |
| `"open quote` | this quotation mark is never closed (character 1) | close the quote |
| `size:5MB` | size: start with > or < , as in size:>5MB (character 1) | add `>` or `<` |
| `newer:soon` | newer: write an age as 30d, 3w, 6m or 2y (character 1) | use a number and a unit |
| `after:yesterday` | after: write a date as 2025-03-01, 2025-03 or 2025 (character 1) | write the date out |
| `has:music` | has: knows attachment, note, case, tag, pdf, image, docx and xlsx | pick one of those |
| `bundle:spam` | bundle: write one of human, newsletters, receipts… | pick one of the bundles |
| `lens:NoSuchLens` | no lens is called that (character 1) | check the lens name in the sidebar |
| `nosuchfield:value` | this field is not known (character 1) | check the spelling, or quote the text: `"nosuchfield:value"` |
| `bcc:bob` | the bcc: search is not available yet (character 1) | see the table above |

A handy trick: text with a colon in it that is not a field, such as `"re:budget"`, works when you put it in quotes.

## Good habits

- Start broad, then narrow with the filters on the left and the timeline. Each click edits the search text, so you can always see and change what is being asked.
- The chips under the result header are the parts of your search. Click one to edit it, the **−** to leave it out, the **×** to remove it.
- When a search is one you will use again, press **Save as a lens**; see [Filters and facets](filters-and-facets.md).
- Results show at most 200 messages at a time, with the exact total in the header ("200 shown of 1,204"). Narrow the search, for instance by date, to see the rest.
