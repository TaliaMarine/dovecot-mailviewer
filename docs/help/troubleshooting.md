# Troubleshooting

> What to do when the index is still building, a search finds nothing, a query is refused, the mailbox password changed, an export has missing messages, or a PDF has no text.

## "The search index is still being built"

```text
The search index is still being built, so results may be missing mail.
```

This notice above the results means Franking is still reading some folder. It is normal after connecting a mailbox and after a long absence of the server. Newest mail is read first, so recent messages are searchable long before old ones. Nothing is wrong and you do not need to do anything; search again later. The full text of a message is read a little after the message is listed, and the text of attachments last, so **recent mail can be found by subject and sender before it can be found by its body**.

## A search finds nothing

Work through these in order:

1. **Is the index complete yet?** See the notice above.
2. **Too many words.** Every word must be found. Remove words until something appears, then add them back: `invoice march acme payment` finds less than `invoice acme`.
3. **Too many filters.** Look at the chips under the header: a leftover `in:`, `date:` or `has:attachment` may be narrowing everything. Remove them with **×**.
4. **Is the mail hidden?** Ignored mail does not appear in normal searches. Try `in:ignored` to look.
5. **Another language or spelling.** Bare words are matched in English, Dutch and French but there is no spelling correction. Try the star form (`factuur*`), or the other language's word.
6. **Numbers.** `4471` only matches exactly `4471`. Use `4471*` to match references that start with it.
7. **A field is taking it too literally.** `subject:invoice` and `from:alice` are text matches in that one place; a bare word looks everywhere (subject, people, body, attachments).
8. **The sender wrote under a different address.** Search the name instead (`from:alice`), not one address.
9. **The mail is in a folder Franking does not index**, or is not on the server anymore.
10. **Dates.** Dates are read as the day a message *arrived*, in UTC. A message arriving just before midnight can fall on the neighbouring day.

To see the whole archive first and narrow down: clear the bar, open a folder, and use the timeline and filters.

## A search is refused

If your search cannot be read, a red line under the search bar says why and where, for example:

```text
this '(' is never closed (character 1)
```

The number is the character position in your text. The most frequent messages and their fixes are listed in [the search guide](search.md#what-is-refused-and-what-to-use-instead). The ones people meet most:

| Message | Meaning |
|---|---|
| the field x needs a value after the colon | you typed `from:` and nothing after it |
| this '(' is never closed / there is a ')' with no '(' | unbalanced parentheses |
| this quotation mark is never closed | a phrase was opened with `"` and not closed |
| a search term is missing at the end | a trailing `OR`, `AND` or `-` |
| this field is not known | a word with a colon that is not a field; quote it (`"re:budget"`) if you meant text |
| the x: search is not available yet | the field exists in the design but is not built |
| no lens is called that | a `lens:` name that does not exist; check the sidebar |
| the lens x does not work | the lens uses something that no longer works; open it and fix it |
| this lens refers back to itself | two lenses use each other |
| the query is too long | at most 500 characters |

Examples of queries that are refused, so you can recognise them (the **Try it** button shows the real message):

```query-error
from:
invoice OR
(budget OR plan
after:last-week
lens:DoesNotExist
```

## Mailbox password changed

If the mail server stops accepting the saved password, Franking shows **"Enter your mailbox password again"**. Enter your mailbox login and the new password and press **Connect mailbox**. Franking has **not** retried in the meantime, so repeated failures did not lock your mailbox. Everything you built (tags, cases, notes, rules) is kept; the index carries on where it stopped.

If the page keeps saying the password is wrong: check it by signing in to your mail with another program, and check that the login is the *mailbox login* (often your full address), not your organisation's sign-in.

## Exports

- **"Waiting…" for a long time.** Exports run in the background one after another; a very large export takes a while. Progress shows as "Writing N of M…".
- **"N no longer on the server".** Those messages were deleted from your mail server after Franking indexed them, so their originals cannot be included. See [Exports](exports.md). The rest of the export is complete.
- **A PDF export failed.** A PDF holds at most 500 messages. Narrow the search, or split it by date.
- **An export is too large.** One export holds at most 50,000 messages. Narrow the search.
- **The download link is gone.** Files are removed after three days. Make the export again.
- **Attachments missing from the ZIP.** Files over 20 MB are left out and listed in the `_index.csv`; pictures embedded in the message body are not attachments.

## PDFs and OCR: words inside attachments

Franking reads the text of attachments so that words inside them can be found:

- PDFs with real text, Word documents, Excel workbooks and plain text files are read.
- A **scanned PDF** or a photo of a page has no text to read. Where the administrator has switched on OCR (optical character recognition), Franking reads the picture instead, in English, Dutch, French and German, in the background and after the rest. Until then, words on a scan cannot be found.
- Some attachments have **no text** on purpose: very large files, password-protected documents, files in unusual formats. In the Attachments shelf they are listed normally; they just never match a word search.
- OCR is never perfect, especially on small or crooked print. Search for a distinctive word instead of a whole sentence, and use the star form.
- Attachment text ranks **lowest**: a word in the subject or body comes before the same word in a PDF.

To check that a word really sits in an attachment, search `attachment:word`: it looks nowhere else. If a bare word finds the message but `attachment:word` does not, the word is in the subject or the body, not in the file.

If you know a message has a PDF with a word and the search does not find it, check in the Attachments shelf that the file is listed (it may still be waiting to be read: the shelf says how many messages are), then open the PDF to see whether it is a scan.

## The radar finds nothing

`is:awaiting-reply` and `is:unanswered-by-me` need to know your own addresses, which they learn from your sign-in and from the **Sent** folder. If the sent folder is not indexed yet, they find little. Wait for indexing to finish, or check that your sent folder is shown in the folder list.

## Things in the wrong bundle

Press **This is…** under the message header and choose the right bundle. It applies to every message from that sender. See [Organizing](organizing.md).

## Still stuck?

Note the exact words of the message, the search text, and what you expected to find, and give them to your administrator. If the problem involves an AI assistant, the token's **Activity** list in *Connections* shows every call it made and why any failed.
