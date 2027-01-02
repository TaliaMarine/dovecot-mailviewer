# Privacy and safety

> What Franking promises about your mail server, what it stores and where, how remote images are handled, what ignoring does, and who can see what.

## The read-only promise

Franking **only reads** your mailbox. The program never sends a command to your mail server that could change anything: it does not delete, move, copy, flag, unflag or mark messages as read or unread, and it does not send mail. It reads messages without marking them seen (so other mail programs will not show them as newly read because Franking looked), and a safeguard built into its source code and tests refuses any change to the mailbox.

Everything you do in Franking (tags, cases, notes, rules, read marks, ignoring, VIPs, bundle corrections, lenses) is stored **in Franking**, never on the mail server. Other programs that use your mailbox will not see it. Deleting a message in another mail program later makes Franking mark it "no longer on the server", but it keeps what you attached to it.

## What Franking stores, and where

| What | Where | Notes |
|---|---|---|
| Your mailbox password | Franking's control database, **encrypted** | sealed under your own key, which is itself wrapped by a master key held in a file on the server; used only to read your mail |
| Who you are, sessions | Franking's control database | sign-in itself is done by your organisation's account system |
| A searchable copy of your mail | **your own database**, separate from everyone else's | sender, recipients, subject, dates, folder, flags, the text of the body and of readable attachments (each up to 256 KB), a short snippet, file names and fingerprints |
| What you made | your own database | tags, cases, notes, lenses, rules, VIPs, read marks, ignore marks |
| Export files | on the server, for three days | then removed |
| The original messages | **only on your mail server** | Franking fetches an original again when you open a message, download it, or export it |

Every person's data lives in a database and a database role of their own, with a random password. The role cannot read any other person's database.

## Remote images and tracking

Many emails contain images loaded from the sender's web server. Loading one tells the sender that the message was opened, when, and from where. Franking therefore **blocks remote images by default** and says how many were blocked.

- **Load images** shows them for this message. They are fetched **through Franking** (an image proxy), so the sender sees Franking's server, not you: your address, your location and your browser stay hidden, and no cookies or referrer are sent. The sender can still tell that the message was opened.
- **Always load images from this sender** remembers the choice for one sender. **Stop loading images from this sender** takes it back.
- Only pictures are passed on, and only from public web addresses; the proxy refuses private network addresses and very large files.
- Scripts in an email never run: messages are shown in a locked-down frame, and the text is cleaned before it reaches your screen.

## What ignoring does

**Ignoring** hides mail from search, counts, the timeline and the folder list, **without deleting anything**. It is kept in Franking and on your mail server, and can be looked at in the *Ignored* view and shown again. See [Organizing](organizing.md). Hidden mail is also left out of lenses, exports that start from a search, the radar and the shelf, and it is closed to AI access tokens.

## Who can see what

- **You** see your own mail and nothing of anyone else's. Every request is answered from your own database.
- **Other users of the same Franking** cannot see your mail, tags, notes or exports: databases and roles are separate, and every download link works only for the person it was made for.
- **Administrators** run the program and the servers. The program does not give them a screen to read your messages, and they can read the audit log. But an administrator who runs the database servers can in principle reach the databases: the encryption protects your mailbox *password*, not the indexed text of your mail. Trust in the people who run Franking is part of the deal, as it is for your mail server itself.
- **An AI assistant** sees only what a token you made allows: the scopes you ticked, the folders, lenses, cases and dates you limited it to, and never the Ignored view. It cannot change your mail server in any case. See [Driving an AI with MCP](ai-agents.md). Mail text shown to an assistant goes to whichever AI service that assistant uses: choose tokens, restrictions and assistants with that in mind, and restrict a token away from mail you would not send to that service.

## The audit log

Franking keeps an audit log of important events: sign-ins and sign-outs, connecting a mailbox, exports (with the search that selected them and how many messages), tokens made, rotated and revoked, and every call an access token made (`mcp.call`), plus refused secrets. It records what happened and who did it, not the content of your mail. Administrators can read it on the server; for tokens, *Connections → Activity* shows you the same calls.

## Good habits

- Use a **short expiry** and the **fewest scopes** for any token, and revoke it when the job is done.
- Keep the master key and the database backup in different places (administrators).
- If you think someone else learned a token secret, **Revoke** it at once in *Connections*. It stops at its next call.
