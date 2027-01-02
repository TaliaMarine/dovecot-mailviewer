# Getting started

> What Franking is, how to connect your mailbox, and a tour of the screen: the sidebar, the list, the reader, the search bar and the timeline.

## What Franking is

Franking is a **read-only viewer and search engine for your mail archive**. Your mail stays where it is, on your Dovecot mail server. Franking reads it, keeps a searchable copy of the text in its own database, and lets you find, sort and export it quickly, even when the archive holds hundreds of thousands of messages in Dutch, French and English.

The most important promise is this one:

> Franking never changes your mail server.

It never deletes, moves, flags or marks a message as read on the server. When you "tag" a message, "put it in a case", "ignore" it or mark it as read, that is remembered **inside Franking only**. Other mail programs that use the same mailbox do not see any of it. The details are in [Privacy and safety](privacy-and-safety.md).

What Franking adds on top of your mail:

| You want to | Franking gives you |
|---|---|
| Find one message among a hundred thousand | A search language with words, people, dates, sizes, attachments and much more ([Search](search.md)) |
| Come back to the same search every week | Lenses: saved searches with live counts ([Filters and facets](filters-and-facets.md)) |
| Sort mail your own way | Tags, hierarchical tags, cases, notes, rules ([Organizing](organizing.md)) |
| See who you write with, and what is waiting | People, organisations, the follow-up radar and the Attachments shelf ([People and attachments](people-and-attachments.md)) |
| Browse your attachments like a drive, and search inside them | The Files place: a tree by label, person, folder, date or type, with a preview and `attachment:word` ([Files](files.md)) |
| Hand mail to someone else | Exports to ZIP, MBOX, CSV, Excel and PDF ([Exports](exports.md)) |
| Let an AI assistant help sort your mail | A safe, revocable connection ([Driving an AI](ai-agents.md)) |

## Signing in and connecting your mailbox

1. **Sign in** with your organisation's account. Franking does not keep a password of its own for this step.
2. The first time, Franking asks you to **connect your mailbox**. Enter the login and password you use for your mail account. Franking checks them with the mail server over an encrypted connection, then stores the password encrypted. It is only ever used to read.
3. Franking starts **indexing** at once: it reads your folders, newest mail first, and keeps the text of each message so that search is instant.

If the mail server one day stops accepting the saved password (you changed it, for example), Franking shows the page "Enter your mailbox password again". Nothing is retried in the meantime, so your mailbox is not locked by repeated wrong attempts. See [Troubleshooting](troubleshooting.md).

## The indexing notice

Right after you connect, a large archive takes a while to read. While any folder is still being read you see this line above the results:

```text
The search index is still being built, so results may be missing mail.
```

It is not an error. Newest mail is indexed first, so recent messages are searchable within moments, while old folders fill in over the following minutes or hours. Searches you run now will simply find more tomorrow. The notice disappears by itself. A message can be found by its subject and people as soon as it is listed, and by the words in its body a little later, once its text has been read. Words inside attachments come last.

## The screen

```text
+-----------------------------------------------------------------+
| [=]  Franking   [ Search mail ............ ] [?]      [theme] [A] |
+----------------+------------------------+-----------------------+
| Places         | Search results         |  The reader           |
| Lenses         | Messages / Conversa... |  Subject, people,     |
| Bundles        | timeline (by month)    |  attachments, text    |
| Tags           | the message list       |                       |
| Cases          |                        |                       |
| Exports        |                        |                       |
| Folders        |                        |                       |
+----------------+------------------------+-----------------------+
```

**The top bar.** The button on the left shows or hides the sidebar (keyboard: `[`). In the middle is the **search bar**; next to it the round **?** button opens this Help. On the right are the theme switch (follow the system, light or dark) and your account menu, which has Connections (when the administrator has turned access tokens on) and Sign out.

**The sidebar** has, from top to bottom:

- **Places**: *People*, *Attachments* and *Files*. Each opens a view of its own; press it again to return to the mail. *Files* shows the attachments as a tree of labels, people, folders, dates or types, with a preview ([Files](files.md)).
- **Lenses**: your saved searches. Each shows how many messages it holds now, how many are new since you last opened it, and a small bar chart of the last 12 weeks.
- **Bundles**: mail sorted by intent (Human, Newsletters, Receipts and invoices, Notifications, Outreach, Security, Calendar, Personal).
- **Tags** and **Cases**: what you have made, with counts.
- **Exports**: the files being written or ready to download.
- **Folders**, the mail server's folders with its own unread counts. While a search is on, this area turns into the **Search filters** (facets); "Back to folders" returns.

**The list** shows the open folder newest first, or your search results best match first. Above it, while searching, you get the **query chips**, the **timeline** and the buttons *Save as a lens*, *Tag these…*, *Add to a case…*, *Export these…* and *Ignore these from now on…*. A switch lets you see results as **Messages**, **Conversations** or **Senders**.

**The reader** shows the open message: sender, recipients, date, folder, size, a download link for the original source, its attachments and the text. Buttons above the text mark it read or unread, show the whole conversation, tag it, ignore it, and add a private note. Remote images are blocked until you allow them.

**The timeline** under the results is a bar chart of the matching mail by month. Click a month to narrow the search to it.

On a phone or a narrow window the sidebar slides in over the list, and the reader takes the whole screen; Esc, or the back arrow, returns to the list.

## Your first five minutes

1. Type a name in the search bar, for example `from:alice`, and press Enter.
2. Press the **?** button and open the [Search](search.md) guide. Every grey example there has a **Try it** button that runs it for you.
3. On the results, click a month in the timeline to narrow them.
4. Open a message and press `l` to give it a tag, or **Tag…**.
5. Press `Ctrl+K` (`⌘+K` on a Mac) to open the command palette. See [Command palette and keyboard](palette-and-keys.md).

## Read and unread in Franking

Opening a message marks it as read **in Franking**. Which rows look read or unread in the list comes from Franking's own record, not from the server; the numbers next to each folder in the folder list are the server's own and are never touched. Press `m` to toggle read/unread for the selected message.
