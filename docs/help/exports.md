# Exports

> Write the messages of a search or a case to a ZIP, MBOX, CSV, Excel, Maildir or PDF file, and what the limits and the word "missing" mean.

An **export** writes a set of messages to a file you can download. It is how you hand mail to an accountant, a lawyer or another mail program, or keep a copy of a case.

## Starting an export

- **From a search:** run the search, then press **Export these…** in the result header. The export covers *every* message the search matches, not only the rows on screen.
- **From a case:** open the case's timeline and press **Export this case…**.
- **From the command palette:** `Ctrl+K` (`⌘+K`), then *Export these…*.

The dialog asks for a **format** (and, for attachments, a layout) and starts the job. Exports are written in the background, so you can go on working.

## The formats

| Format | What you get | Good for |
|---|---|---|
| **ZIP of .eml files** | one file per message, byte for byte what your mail server holds | opening in any mail program, forwarding as evidence |
| **One MBOX file** | all the messages in a single file | importing into most mail programs |
| **CSV (a spreadsheet)** | date, sender, recipients, subject, folder, size and tags; no message text | listing and counting in a spreadsheet |
| **JSON** | the same details as the CSV, for programs | scripts and other tools |
| **XLSX (an Excel workbook)** | the same columns as the CSV in a workbook | Excel, LibreOffice, Numbers |
| **Maildir folders in a ZIP** | your folders, each message byte for byte, with its flags (read, flagged, replied) in the file name | moving mail into a mail server or program that reads Maildir |
| **Attachments in a ZIP** | every attachment, each distinct file once, and an `_index.csv` saying which messages carried it | collecting all the invoices of a year |
| **PDF (the text, with contents)** | the messages as text, with a cover page, a table of contents, bookmarks and page numbers | reading or printing; up to 500 messages |

**The attachments ZIP has two layouts.** *All files together* puts every file at the top of the ZIP. *A folder for each message* puts each file in the folder of the first message that carried it, and the index lists the other messages that carried the same file. Files over 20 MB are left out and listed in the index.

**The PDF is not a picture of the original.** It is a clean text rendering: images and layout are left out, and attachments are listed with their fingerprints rather than appended.

A good pairing for a tax year: put the mail in a case, export the case as **PDF** for reading, and as **Attachments in a ZIP** for the invoices.

## Where to download

Each export appears under **Exports** in the sidebar:

- *Waiting…* while it is queued;
- *Writing 120 of 340…* while it runs;
- when ready: a **Download** link with the number of messages and the file size.

The file is **kept for three days** and then removed. The **×** beside an export removes it at once (and deletes the file). Only you can download your files.

## Limits

| Limit | Value |
|---|---|
| Messages in one export | 50,000 (you are told when a search chooses more; narrow it, for instance by date) |
| Messages in a PDF | 500 |
| An attachment in the attachments ZIP | 20 MB (larger files are listed, not included) |
| How long a file stays available | 3 days |
| Exports made by an AI access token | at most 10,000 messages, and only mail the token may see |

Hidden (ignored) mail is never part of an export that starts from a search or a case.

## What "missing" means

The notice for a finished export can say, for example, "340 messages, 12 MB, 2 no longer on the server".

Franking writes the file from the messages as they are when the export runs, and for formats that hold the original message (.eml, MBOX, Maildir, attachments) that means **fetching the original from your mail server again** (it only reads). If a message was deleted from the server after Franking indexed it, or vanished between your search and the export, its original is gone and it cannot be included. Such a message is counted as **missing**, and the export still finishes with everything else.

If many messages are missing, your mail server was cleaned up after the last sync. You will still find them in Franking as removed messages (a case timeline marks them "no longer on the server"), but no export can contain text the server no longer holds.

## Exports and privacy

Every export is recorded in the audit log with the search that selected it and the number of messages. A download link only works for the person who made the export. See [Privacy and safety](privacy-and-safety.md).
