# People and attachments

> The People view with organisations and the follow-up radar, and the Attachments shelf that lists every file once, with duplicates found by content.

Two places in the sidebar look at your archive from another angle than a list of messages: **People** (who you write with) and **Attachments** (every file ever sent). Press either one to open it, and press it again to go back to the mail.

## People

Open **People** in the sidebar. Franking has read the senders and recipients of all your mail and merged them by **email address** (capitals do not matter), so `Alice@Example.org` and `alice@example.org` are one person.

**The list.** Each row is a person with how much mail they sent you and how much you sent them, and the date of the last contact. Above it you can:

- search by **name or address** (the search box in the People view, not the main bar);
- order by **Most mail**, **Latest contact** or **Name**;
- tick **VIPs only**;
- switch between **People** and **Organisations**.

**Organisations** group people by their mail domain (`acme.example`). A row shows how many people you know there and how many of them are VIPs. Choose one and the People list shows everyone at that organisation, with two shortcuts: **Show everyone**, and **Search their mail**, which runs `from:@acme.example` in the main view.

**The person card.** Choose a person to see:

- the buttons **Mail from them**, **Mail to them**, **Everything with them** and **Everyone at …** (their domain), each of which runs the matching search in the mail view;
- **Mark as VIP**, so their mail matches `is:vip` (the mark stays in Franking);
- how many messages you received and sent, the first and last contact, how many conversations you share, and how many **files you exchanged** (each distinct file counted once);
- **You reply in** and **They reply in**: the typical time each side takes to answer, measured over shared conversations. Replies after 90 days are not counted;
- a small chart of mail by month, received above the line and sent below;
- **Names seen** when the same address wrote under several names;
- **Possibly the same person**: other addresses that wrote under the same name. They are suggestions only; Franking does not merge them for you.

The searches behind the buttons are ordinary searches, so you can reuse them:

```query
from:alice@example.org
to:alice@example.org
participant:alice@example.org
from:@acme.example OR to:@acme.example
participant:@acme.example has:attachment
```

## The follow-up radar

The radar answers two questions by looking at the shape of your conversations. There is no artificial intelligence in it.

| Question | Search | It finds |
|---|---|---|
| What am I waiting on? | `is:awaiting-reply` | a message **you** sent that asks something, where nobody has written in the conversation since, for 3 days or more |
| What do I owe an answer to? | `is:unanswered-by-me` | a message **to you** that asks something, where you have never written afterwards |

A message "asks something" when one of its own lines (not a quoted reply) ends with a question mark. Mailing lists, "no-reply" senders, and drafts, trash and junk are left out.

Change the waiting time with an age: `awaiting:1w`, `awaiting:1m`, `unanswered:2w`. The sidebar's lens templates *Waiting on others* and *Needs reply* are exactly these two searches; add them as lenses to watch the counts.

```query
is:awaiting-reply
is:awaiting-reply to:@acme.example
awaiting:2w
is:unanswered-by-me is:vip
unanswered:1m from:@client.example
```

The radar needs to know which addresses are yours. It learns them from the address you signed in with, and from senders found in your sent folder (which also finds aliases). Until your sent folder has been indexed, the radar finds little.

## The Attachments shelf

Open **Attachments** in the sidebar. It lists **every file that ever arrived or was sent, each distinct file once**, however many messages carried it.

**How duplicates are found.** Each attachment is fingerprinted by its content (a SHA-256 hash). The same file attached to ten emails, even under different names, is one row that says "sent 10 times in 6 conversations" and lists the other names it carried. Attachments are read in the background, so a notice says when some messages are still being read and their files are not listed yet.

**Asking for files.** At the top of the shelf:

| Control | What it does |
|---|---|
| *Which mail?* | a search in the [search language](search.md) that chooses the mail whose files are listed |
| *File name* | part of a file name |
| Order | *Latest first*, *Largest first* or *Sent most often* |
| **Show** | runs it |
| **Clear filters** | resets everything |

```query
from:alice ext:pdf newer:1y
has:attachment from:@accountant.example
ext:xlsx date:2025
mime:image/* newer:6m
size:>5MB has:attachment
att:>=3
```

A shelf asked for `ext:pdf` lists the PDFs themselves, not every other file of messages that also carried one.

**Filters on the left** count the files by *Type* (Images, PDFs, Documents, Spreadsheets, Presentations, Archives, Audio and video, Other), *Extension*, *Size* (under 100 KB, 100 KB to 1 MB, 1 to 10 MB, over 10 MB), *Sender* and *Year*. Click a value to filter, click again to clear. As in the mail view, each count leaves out its own filter.

**Table or gallery.** *Table* shows the name, type, size, how often it was sent, and the date it was last sent, with a line for the subject and sender of the newest message that carried it. *Gallery* shows tiles, with a picture preview for images up to 2 MB.

**Actions on a file.**

- **Open** (PDFs open in a new tab) or **Download**;
- **Open message** jumps to the newest message that carried it, in the mail view;
- **All N messages** lists every message that carried the file, with its name there and a download link for each. Close the list with *Close this list*.

You can also fetch all the files of a search at once, as an export: [Exports](exports.md) (*Attachments in a ZIP*).

## Words inside attachments

The text of PDFs, Word and Excel documents and plain text files is read and searched together with the message. A bare word such as `insurance` finds a message whose only mention is inside a PDF, ranked below messages that mention it in the subject or body. To look **only** inside attachments, use `attachment:insurance`: it ignores the subject, the people and the body, and in the shelf it lists only the files that contain the word.

```query
attachment:insurance
attachment:"total due" has:pdf
attachment:invoice* newer:1y
```
 Scanned pages without real text are read by OCR where that is switched on. Things that cannot be read (too large, password protected, unusual types) simply have no text. See [Troubleshooting](troubleshooting.md).
