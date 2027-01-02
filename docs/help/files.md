# Files

> Browse the attachments of your mail like a drive: by label, person, folder, date or type, with a preview, a search that looks inside the files, and labelling of a whole directory.

The **Files** place shows every attachment of your mail as a **virtual file system**. Nothing is copied and nothing is uploaded: a file in Files is the attachment that still sits in its message on your mail server, shown in a tree so that you can walk through it like a drive. Open it from the sidebar, under *Places*, next to *People* and *Attachments*. The address of the page keeps the root, the directory, the scope and the open file, so you can bookmark or share a link to exactly what you see.

## What the Files place is

Three panes, side by side on a wide screen:

```text
+--------------------+---------------------------------+------------------------+
| Labels People ...  | Labels > Clients > Acme         | The open file          |
| v Clients      212 | 37 files   [x] Include subfolders| invoice_3.pdf          |
|   v Acme       131 | [Label these...] [Export...]     | [ Preview | Text ]     |
|     Invoices    54 | > invoice_3.pdf  PDF 212 KB  x3  | From, date, folder     |
|     Contracts   12 |   scan_0412.jpg  Image 1.4 MB    | Labels, sent 3 times   |
|   > Globex      81 |   q4_budget.xlsx Excel 88 KB     | [Show message] [Label] |
| (no label)      40 |                                  |                        |
+--------------------+---------------------------------+------------------------+
```

- **Left: the tree.** Switch the *root* at the top, then open directories one level at a time. Each directory shows how many distinct files are inside it, counted over everything below it.
- **Middle: the files of the open directory.** As a **list** (name, type, labels, size, newest sender, date, how often it was sent) or as a **grid** of cards. A line above it shows where you are; every part of it is a link. Order them by *Latest first*, *Largest first* or *Sent most often*.
- **Right: the open file and where it came from.** The file is shown in place, and above it is the message that carried it: subject, sender, date, folder, labels, and how many other messages carried the same file.

On a phone the three panes are one at a time: use **Directories**, **Files** and **Preview** at the top.

Each file is listed **once**, however many messages carried it. Files are recognised by a fingerprint of their content (a SHA-256), so the same PDF attached to ten mails is one file that says it was sent ten times.

Messages are read in the background. While some are not read yet, a line says *"N messages are still being read: the list is not complete yet"*.

## The five roots and how a file appears under several labels

A **root** decides how the tree is built. Switch between them with the buttons at the top of the tree, or with `[` and `]`.

| Root | Directories | Notes |
|---|---|---|
| **Labels** | your [tags](organizing.md), nested by their slashes: `Clients`, then `Clients/Acme`, then `Clients/Acme/Invoices` | the last directory, **(no label)**, holds the files whose messages carry no tag |
| **People** | the sender's organisation (its domain), then the sender's address | the directory of a sender shows their name |
| **Folders** | your mail folders, split by their own separator | a message that sits in two folders puts its files in both |
| **Dates** | the year, then the month the mail arrived | |
| **Types** | the kind of file (PDFs, Images, Documents, Spreadsheets…), then its extension | see the note below |

**A file can be in several places at once.** A label belongs to a *message*, and a file is in the directory of every label on every message that carried it. A PDF sent in two mails, one tagged `Clients/Acme/Invoices` and the other tagged `Finance/2025`, shows under both. So:

- The number next to a directory counts **distinct files** below it. Two children can hold the same file, so the numbers of the children do not add up to their parent.
- A file is never moved or copied. *Show in folder…* in the right pane lists every place the newest message puts the file, in every root.
- In the list, **Include subfolders** decides whether a directory shows only the files that sit directly in it, or everything below it too. At the top of a root, everything is listed, because a root holds no file of its own.

The directory **(no label)** is the to-do list: the files nobody has labelled yet.

In the **Types** root a directory is a *kind* of file, which is not exactly something you can write as a search. Labelling such a directory is *approximate*, and Franking says so (see below).

## Searching inside files with attachment:

The box at the top of the place is the **scope**. It takes the normal [search language](search.md), and it narrows both the **counts in the tree** and the **files in the list**. A directory that the scope leaves empty stays in the tree, in italics and with a count of 0, so the tree never changes shape under you.

The new term is `attachment:word`. It looks **only inside attachments**: in their text (PDFs, Word and Excel documents, text files, scans read by OCR) and in their names. It lists only the files that hold the word, not the other attachments of the same message.

```query
attachment:insurance
attachment:"total due" has:pdf
attachment:invoice* newer:1y
```

It combines with every other term. File terms such as `ext:`, `mime:`, `filename:` and `has:pdf` choose which *files* are listed; message terms such as `from:`, `date:`, `newer:` and `tag:` choose which *messages* count.

```query
ext:pdf
ext:pdf attachment:invoice from:@acme.example
mime:image/* newer:6m
filename:scan* date:2025
attachment:"wire transfer" -tag:Invoices
```

Under the box are three examples you can press: *Only PDFs*, *Words inside files* and *From last year*. When a scope is on, the list shows a **Scope: …** pill with a × to clear it, and the terms are also shown as chips that you can edit or remove. `Esc` clears the files you chose first, then the scope. A search that cannot be read is explained under the box, with a *Search help* link.

If a scope finds nothing, the empty list suggests `attachment:`. If you expect a word to be found and it is not, see [Troubleshooting](troubleshooting.md): only words that Franking could read are searchable.

## Previewing a file

Click a file, or move to it with the arrows and press `Enter`. The right pane shows it **in place**:

- **pictures** are drawn as they are;
- **PDFs** are drawn page by page in an isolated frame that cannot reach your session;
- **text, CSV and code** are shown as text, never as web pages;
- anything else, and anything a browser could run, is a card with its name, type and size. Nothing is ever executed.

Every file has a **Download** button and a **Text** tab with the words Franking read out of it, which is what `attachment:` searches. The context above the preview says which message carried the file; **Show message** leaves the Files place and opens that message in the mail view, **Show conversation** lists its whole thread, and **Add to a case…** and **Label…** work on that message. *List them* shows every other message that carried the same file.

## Labelling a directory, and Undo

Labels are [tags](organizing.md): a tag goes on a **message**, and the files of that message are then in the directory. The buttons above the list act on **these files**, which is:

- **the files you chose** in the list, when you chose some (click, `Shift`+click, `Ctrl`/`⌘`+click, or `Space`); they act on the messages that carried them, or
- **the whole open directory**, with everything below it, when nothing is chosen. The scope counts: *"ext:pdf"* on *Clients/Acme* labels only the mail of Acme that has a PDF.

| Button | What it does |
|---|---|
| **Label these…** | adds or removes a tag, with a preview of how many messages would change |
| **Export these…** | exports the attachments as a ZIP (you can still pick another format) |
| **Add to a case…** | puts the messages in a case |

This is the same staged action as everywhere in Franking: **preview first**, then apply; if more or fewer messages matched by the time you apply, the notice says so; and **Undo** stays possible for 24 hours. After a label changes, the tree is read again, so a new label appears in it at once, with its count.

Three cases are limited on purpose:

- A directory that cannot be written as a search (a folder named like a keyword of the search language, or a very long search) cannot be labelled as a whole. Choose its files instead.
- In the **Types** root the button says the selection is *approximate*: it picks every message that has a file of that kind.
- At the top of a root, with no scope, the buttons are off: open a directory first, or narrow the scope, so that nothing is done to the whole archive by accident.

Nothing is ever written to your mail server.

## What is not there yet

- **Labels on a single file.** A label belongs to a message, so all the files of a message share its labels. Labelling one attachment alone, and moving files between directories by dragging, come later.
- **Thumbnails.** The grid shows an icon for the type of file, not a picture of it.
- **Office documents are not drawn.** Word, Excel and PowerPoint files show a card and their Text tab.
- **Categories and cases as roots**, and the review of labels that an AI only *proposes*.
- A file whose message was removed from the server cannot be previewed or downloaded.

## Keyboard

| Keys | Action |
|---|---|
| `/` | jump to the scope box |
| `[` and `]` | previous and next root |
| `↑` `↓` `←` `→`, `Home`, `End` in the tree | move, open and close directories; `Enter` opens the directory |
| `↑` `↓` (and `←` `→` in the grid), `Home`, `End` in the list | move between files; `Shift` with an arrow extends the choice |
| `Space` | choose or unchoose the file that has the focus |
| `Enter` | open the file in the preview |
| `o` | show the message of the file |
| `l` | label the files you chose, or the file that has the focus |
| `Esc` | clear the chosen files, then the scope |

The full list of shortcuts is in [Command palette and keyboard](palette-and-keys.md). Everything in the place can be done with the keyboard alone, and what changes (for example *"12 files in Clients / Acme"*) is announced to screen readers.

## How an AI fills the label tree

The tree is only as rich as your labels. If the tree says *"The label tree is empty"*, or **(no label)** is the biggest directory, you can label by hand, in bulk, with rules, or let an AI assistant do it: it connects through a token that you make and can revoke, reads your mail (and the text of your attachments), and applies hierarchical labels such as `Clients/Acme/Invoices`. Everything it does is on the activity page of its token and can be undone as one batch. The steps, a ready-to-paste prompt and the safety limits are in [Driving an AI](ai-agents.md).

Related pages: [Organizing your mail](organizing.md) for tags, [People and attachments](people-and-attachments.md) for the attachment shelf, and [Exports](exports.md).
