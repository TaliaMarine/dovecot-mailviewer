# Filters, timeline and lenses

> Narrow a search with the filter rail and the timeline, read results as messages, conversations or senders, and keep searches you repeat as lenses.

Every control on this page does the same thing in the end: it **edits the text of your search** and runs it again. Nothing is hidden behind a button. You can always see, copy and change the query that produced the results you are looking at.

## The filter rail (facets)

While a search is on, the sidebar's folder list turns into **Search filters**. The rail shows where the matching mail is:

- **Folders**: every folder that holds matches, with how many. Click one to add `in:FolderName` to your search; click it again to remove it.
- **Attachments**: "With attachments" with its count. Click to add or remove `has:attachment`.
- **Hidden mail**: the **Ignored** switch, which shows only mail you have chosen to hide (see [Organizing](organizing.md)).
- **Ignore rules**: if you have any, each rule with how many messages it hides and a *Delete* button.
- **Back to folders** returns to the plain folder list and clears the search.

The total at the top ("1,204 messages match") is the server's exact count, not a guess.

**Each count leaves out the filter it names.** If you click the folder *Archive*, the counts of the other folders do not drop to zero: they still show how many matches each folder would give, so you can swap folders with one click. The same holds for the attachment count.

Two folders chosen at once means "in both", which only happens for mail filed twice. To see two folders together, write them yourself with OR:

```query
invoice (in:INBOX OR in:Archive)
invoice in:INBOX
```

## The query chips

Under the result header, your search is shown cut into **chips**, one for each word, phrase, field, OR-group or parenthesis group:

| Control on a chip | What it does |
|---|---|
| Click the chip text | puts the query in the search bar with that part selected, ready to retype |
| **−** (leave out) | runs the search with that part negated (`from:acme` becomes `-from:acme`) |
| **+** (include again) | shown on a negated chip: takes the minus away |
| **×** (remove) | runs the search without that part |

Chips are the quickest way to refine a search you did not write yourself, such as one opened from a lens or a tag.

## The timeline

The bar chart under the header is **Messages by month**: how the matching mail is spread over time, oldest on the left. The busiest month is named beside the chart, and years are marked under the bars.

- **Click a bar** to narrow the search to that month. Franking puts `date:2025-03` in the search, replacing any other date terms you had. Click the same bar again to take the date away.
- **Drag across the bars** to scrub: the month under the pointer follows it, and it opens when you let go.
- **Keyboard**: Tab into the chart, then Left and Right arrows (or Up and Down) move between the months that have mail, Home and End jump to the first and last month, and Enter chooses one.
- **Counts by month** under the chart is the same information as a table, for screen readers and for exact numbers.

```query
invoice date:2025-03
invoice after:2025-01-01 before:2025-07-01
```

## Results as messages, conversations or senders

Next to the result header is a switch with three views of the same search:

| View | One row for each… | Use it to… |
|---|---|---|
| **Messages** | matching message | read and tag individual messages |
| **Conversations** | conversation (thread): the best match, with how many messages of it match | follow a discussion without ten rows of "Re:" |
| **Senders** | sender address: the best match, with how many of their messages match | see who wrote the most about a subject |

The count in the header reads, for example, "37 conversations, 112 messages". Choosing a conversation and then **Show the conversation** in the reader lists every message of that conversation, one by one.

The other switch, **Row density**, makes the rows comfortable or compact. It only changes how much fits on screen.

## Lenses: saved searches with live counts

A **lens** is a search you have saved under a name. It keeps the query, not the messages, so it is always up to date, and it never shows hidden (ignored) mail.

**Make one.** Run any search and press **Save as a lens** in the result header. The dialog shows the query as it will be kept and asks for a name (up to 100 characters). Lenses are in the sidebar at once.

**Read one.** Each lens in the sidebar shows:

- its name; the query appears as a tooltip when you point at it;
- how many messages it shows now;
- an "N new" count of messages that arrived since you last opened it;
- a tiny bar chart of the last 12 weeks, so you can see whether it is busy.

Click a lens to run it in the search bar. Counts are read again every minute. The **×** beside a lens deletes the lens (never the mail).

A lens shows **Needs attention** when it cannot be counted, for example because it refers to another lens that was deleted. Open it, fix the query, and save it again.

### Starting from a template

*Start from a template* lists ready-made lenses you can add with one click, then edit:

| Template | Its query |
|---|---|
| Attachments this month | `has:attachment newer:30d` |
| Large mail | `size:>5MB` |
| Flagged | `is:flagged` |
| Waiting on others | `is:awaiting-reply` |
| Needs reply | `is:unanswered-by-me` |
| VIPs | `is:vip` |

### Lenses inside lenses

A search can use a lens by name with `lens:`, and so can another lens. That lets you build a small vocabulary:

```query
lens:VIP
lens:VIP has:attachment newer:1y
lens:Work -lens:VIP
lens:Invoices date:2025
```

These examples assume lenses with those names; use yours. If you name a lens that does not exist you get "no lens is called that". If two lenses end up using each other, Franking refuses with the chain: `Work → Clients → Work`. Lens names are not case sensitive; quote names with spaces: `lens:"Clients in Belgium"`.

## Tips

- **Pin down, then save.** Build the search with the rail and the timeline, read the chips, then save it as a lens.
- **A lens is also a restriction you can give to an AI.** When you make an access token you can limit it to one lens; see [Driving an AI with MCP](ai-agents.md).
- Counts in the rail and on lenses never include hidden mail, so they match the list.
