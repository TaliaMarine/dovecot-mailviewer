# Organizing your mail

> Tags, hierarchical tags, cases, notes, bulk actions with a preview and Undo, rules, VIPs, bundles and ignoring mail. Everything stays inside Franking.

Everything on this page is **your own filing system, kept inside Franking**. None of it is written to your mail server: other mail programs will not see your tags, cases, notes or rules, and the messages stay exactly where and how they are. That is also why everything here is safe to try, and why most of it can be undone.

| Tool | Best for |
|---|---|
| **Tags** | labelling mail by kind, client, topic or status; a message can carry many |
| **Hierarchical tags** | tags inside tags (`Clients/Acme/Invoices`) |
| **Cases** | gathering the mail of one matter (a dispute, a tax year) in date order, with notes |
| **Notes** | a private remark on one message |
| **Rules** | doing the above automatically for new mail |
| **VIPs** | people whose mail you always want to see |
| **Bundles** | mail sorted by intent (newsletter, receipt, human…) by Franking itself |
| **Ignore** | hiding mail you never want to see in searches |

## Tags

**Tag one message.** Open it and press `l`, or press **Tag…** above its text. Choose an existing tag, or *New tag…* and type a name.

**Tag many messages at once.** Run a search, then press **Tag these…** in the result header. The dialog works on *every* message that matches the search, not only on the rows on screen, and tells you how many that is.

Tags are listed in the sidebar with a colour dot and a count. Click one to search for it (`tag:Name`).

```query
tag:Invoices
tag:Invoices newer:3m
-has:tag from:@acme.example
```

### Hierarchical tags

A slash in a tag's name makes a hierarchy, like folders in a file browser: `Clients/Acme/Invoices` is a tag called `Invoices` inside `Acme` inside `Clients`. Rules for names:

- 1 to 128 characters in all;
- up to 6 levels deep;
- each part between slashes at most 40 characters;
- not case sensitive (`clients/acme` and `Clients/Acme` are the same tag).

You can tag a message with the leaf only. It does not automatically get the parents. To find a whole branch, end the search with `/*`:

```query
tag:Clients/Acme/Invoices
tag:Clients/Acme/*
tag:Clients/*
tag:Clients/* -tag:Clients/Acme/*
```

`tag:Clients/*` finds messages tagged `Clients` or anything below it. `tag:Clients/Acme` alone finds only messages tagged exactly `Clients/Acme`.

A good scheme keeps two or three levels: who or what, then kind, for example `Clients/Acme/Contracts`, `Personal/Tax/2025`, `Admin/Bank`.

### Managing tags

Press **Manage** next to *Tags* in the sidebar (or choose *Manage tags…* in the command palette). For each tag you can:

- **rename** it: edit the name and press Enter or move on;
- pick one of ten **colours** (Blue, Orange, Green, Purple, Olive, Teal, Pink, Slate, Lime, Brown), or none;
- see how many messages carry it;
- **delete** it: this takes the tag off every message and **cannot be undone**, so Franking asks first and says how many messages it is on.

## Bulk actions: preview first, Undo after

Tagging, putting in a case, and the rule backfill all work the same careful way:

1. You choose a set of messages (by search, or a single message).
2. Franking **previews**: "**312** of 340 messages would change (28 already have the tag)", with a few example messages and how they spread over folders. Nothing has happened yet.
3. You press the action button. If the set is over 1,000 messages the button says the number ("Add for 1,204 messages"), so you cannot do it by accident.
4. The notice "Tagged 312 messages “Invoices”." appears with an **Undo** button. If the set of matching messages moved between the preview and your click, the notice says so ("3 more matched than the preview said").

An applied action can be **undone for 24 hours**: the Undo button in the notice (on screen for about half a minute) reverses exactly what was changed, and only that. If you miss the button, the same effect is a search away: select the same messages (for example `tag:Invoices`) and choose *Remove a tag*. In the command palette, one *Undo all of it* reverses every step of a chain at once.

## Cases

A **case** is a collection of messages for one matter: a tax year, a dispute, a house purchase. A message can be in any number of cases. Unlike a tag, a case has a **timeline**, a status and notes.

- Put messages in a case with **Add to a case…** in the result header, or with `c` on the open message. Choose a case or *New case…* (name up to 80 characters). The same preview and Undo apply. You can also choose *Take out of a case*.
- Cases are listed in the sidebar with counts. Click one to search `case:"Name"`. Closed cases are marked "closed".
- The hourglass button beside a case opens its **timeline**: every message in date order, with a marker where weeks pass with no message ("No messages for 42 days"). Here you can:
  - add a private **note** to any message of the case (up to 5,000 characters; `Ctrl+Enter` or `⌘+Enter` saves);
  - press **Show in search** to list the case's messages;
  - press **Export this case…** to write them to a file ([Exports](exports.md));
  - **Close the case** (it stays searchable) or reopen it;
  - **Delete** it: removes the case and its notes, never the messages.
- A timeline shows at most the oldest 2,000 messages of a very large case and says so. Hidden (ignored) messages are not shown, and the timeline tells you how many there are.

```query
case:"Tax 2025"
case:"Tax 2025" has:pdf
-case:"Tax 2025" from:@accountant.example
has:case
```

## Notes on messages

Open a message and press **Add a note…** to write a private note on it (up to 20,000 characters). Press `Ctrl+Enter` (`⌘+Enter`) to save. The note is marked private: it stays in Franking, and a small note mark shows on the message's row in lists. Search your notes with `note:` and find every annotated message with `has:note`.

```query
note:refund
has:note
has:note -has:case
```

## Rules: do it for new mail too

A **rule** says: *when new mail matches this search, add this tag and/or put it in this case.* Open the list with **Rules…** in the command palette (`Ctrl+K`) or **Manage** next to *Cases*.

To make a rule: give it a name, write the search (or start from the results you have on screen with *Make a rule from this search…* in the palette), choose the tag and/or the case, and press *Make the rule*.

- A rule only acts on mail that arrives **after** you make it, once the message's text has been read. Mail you already have is left alone until you decide otherwise.
- **Apply to mail that is here…** runs the backfill: it first *previews* how many existing messages each action would change, then you press **Apply**, and can **Undo** it the same way as any bulk action.
- **On** switches a rule off and on. Each rule shows how many messages it has acted on so far.
- **Delete** removes the rule; what it tagged stays tagged.

```query
from:@acme.example has:pdf
from:@bank.example subject:statement
bundle:newsletters from:@shop.example
```

## VIPs

Mark the people whose mail matters most. Open **People** in the sidebar, choose a person, and press **Mark as VIP** (press again to clear it). A VIP's messages match `is:vip`, the *VIPs* lens template shows them all, and the People list can show **VIPs only**. The mark is yours: it is not written to the mail server.

```query
is:vip newer:7d
is:vip is:unanswered-by-me
is:vip has:attachment
```

## Bundles and "This is…"

Franking sorts every message into one **bundle** by what it is, using fixed rules on the headers and text (no guessing service, and nothing leaves your server):

| Bundle | What it holds |
|---|---|
| Human | people who write to you, and people you write to |
| Newsletters | mailing lists and bulk mail you can unsubscribe from |
| Receipts and invoices | invoices, receipts, orders and payments |
| Notifications | automatic mail from services and systems |
| Outreach | first contact from people who want something from you |
| Security | sign-in alerts, verification codes and password resets |
| Calendar | invitations and replies to them |
| Personal | mail you put here yourself; nothing is sorted here automatically |

The sidebar lists the bundles with counts; click one to search it. In the reader, a line under the header says which bundle the message is in, how sure Franking is, and the reasons in words. When it is wrong, press **This is…** and choose the right bundle: the correction applies to **all mail from that sender**, old and new. **Let the rules decide again** takes your correction away.

```query
bundle:receipts date:2025
bundle:human is:unread
bundle:security newer:30d
-bundle:newsletters -bundle:notifications is:unread
```

## Ignoring mail

Ignoring hides mail you never want in your way, without deleting anything.

- **Ignore one message**: press **Ignore this message** in the reader.
- **Ignore a kind of mail from now on**: run a search that finds it, press **Ignore these from now on…**, read the preview ("412 messages would be hidden, in INBOX and Archive", with a sample) and confirm. That makes an **ignore rule**: it hides today's matches and every future one.

Hidden mail stays out of search, counts, the timeline and the folder list. It is **kept**, and you can always look: choose **Ignored** in the filter rail while searching, or search `in:ignored`. In that view each message says why it is hidden ("by hand", or "rule Newsletters") and has **Show it again**. To stop a rule, delete it in the rail's *Ignore rules* list; the message tells you how the hidden count changed.

```query
in:ignored
in:ignored from:@shop.example
```

An ignore rule cannot use `is:ignored`, `in:ignored` or `lens:` (a rule is what hides mail, so it must not depend on what is hidden, or on a lens that someone edits later). The Ignored view is never opened to an AI access token.
