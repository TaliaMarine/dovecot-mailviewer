# Command palette and keyboard

> The Ctrl+K palette with chained actions such as from:acme › tag Invoices, and every keyboard shortcut in Franking.

Franking can be used without a mouse. This page lists every shortcut that exists, and explains the command palette, which is the fastest way to change many messages at once.

## The command palette

Press **`Ctrl+K`** (**`⌘+K`** on a Mac), from anywhere, to open the palette. It is a single line where you type either a **command** or a **chain**. `Esc` closes it.

### Commands

With an empty line, or by typing a few letters, the palette lists its commands. Choose one with the arrow keys and press Enter:

| Command | What it does |
|---|---|
| *Tag these…* | opens the tag dialog for the messages of the search on screen |
| *Put these in a case…* | opens the case dialog for them |
| *Export these…* | opens the export dialog for them |
| *Make a rule from this search…* | opens *Rules* with the search filled in |
| *Rules…* | lists your rules |
| *Manage tags…* | rename, recolour or delete tags |
| *Save this search as a lens…* | saves the search on screen |

*Tag these…*, *Put these in a case…* and *Export these…* need a search with results on the screen; *Make a rule…* and *Save this search as a lens…* use the search on screen too.

### Chains: select, then act

A chain is a search followed by one or more actions, each step separated by **›** (or by ` > ` with a space on each side, for keyboards that have no › key):

```text
from:acme › tag Invoices › case Bookkeeping
```

Read it as: *select the mail from acme, tag it Invoices, put it in the case Bookkeeping.*

| Step | Written as | Does |
|---|---|---|
| the first step | any search in the [search language](search.md) | chooses the messages |
| add a tag | `tag Name` | adds that tag |
| take a tag off | `untag Name` | removes that tag |
| put in a case | `case Name` | adds them to that case |
| take out of a case | `uncase Name` | removes them from that case |

More examples:

```text
from:@bank.example has:pdf › tag Admin/Bank
date:2025 bundle:receipts › tag Invoices › case "Tax 2025"
tag:Inbox/Todo is:read › untag Inbox/Todo
```

- **Use quotes** when a name has spaces: `case "Tax 2025"`. Tag and case names are matched without caring about capitals.
- The tag or case must **already exist**. The palette says so if it does not: make it first in the tag or case dialog.
- A chain that **starts with an action** (`tag Invoices`) uses the search on screen as its first step.
- While you type the last step, the palette completes verbs (`tag`, `untag`, `case`, `uncase`) and the names of your tags and cases. `Tab` takes the highlighted one.

**Preview, then do it.** Press Enter once: the palette does **nothing yet** and instead says how many messages the search selects and how many each step would change ("Step 2: add the tag Invoices: 412 of 430 messages would change"). Press Enter again to do all steps. Change the line to start over.

**One Undo.** After a chain ran, *Undo all of it* (or `Ctrl+Z` / `⌘+Z`) reverses every step together. The changes stay undoable for 24 hours through the same bulk-action mechanism as the dialogs ([Organizing](organizing.md)). Nothing is ever written to your mail server.

Everything the palette says is also announced to screen readers, and it works with the keyboard alone.

## Good first steps for a chain

The first step can be any search in the language. A few useful ones:

```query
from:@acme.example -has:tag
is:unread bundle:newsletters older:1m
tag:Inbox/Todo is:read
date:2025 has:pdf
```

## Keyboard shortcuts

Single-letter shortcuts work in the mail view when you are **not typing in a text field** and are not holding Ctrl, ⌘ or Alt.

### Everywhere

| Keys | Action |
|---|---|
| `Ctrl+K` / `⌘+K` | open the command palette (works even while typing) |
| `?` | open this Help |
| `Esc` | close the open dialog, Help or palette |

### In the mail view

| Keys | Action |
|---|---|
| `j` or `↓` | next message in the list |
| `k` or `↑` | previous message |
| `Enter` or `o` | open the selected message in the full reader (on a phone: full screen) |
| `Esc` or `u` | close the full reader or the folder overlay, back to the list |
| `m` | mark the selected message read or unread (in Franking only) |
| `l` | tag the open message |
| `c` | put the open message in a case |
| `[` | show or hide the folder sidebar (on a phone: open it over the list) |
| `/` | jump to the search bar |

### In the Files place

These work when you are **not typing in a text field**. The Files place is described in [Files](files.md).

| Keys | Action |
|---|---|
| `/` | jump to the scope box |
| `[` / `]` | previous / next root (Labels, People, Folders, Dates, Types) |
| `↑` `↓` `←` `→`, `Home`, `End` in the tree | move between directories, open and close them |
| `Enter` in the tree | open the directory |
| `↑` `↓` (and `←` `→` in the grid), `Home`, `End` in the list | move between files; `Shift` with an arrow extends the choice |
| `Space` | choose or unchoose the file with the focus |
| `Enter` | open the file in the preview |
| `o` | show the message of the file, in the mail view |
| `l` | label the chosen files, or the file with the focus |
| `Esc` | clear the chosen files, then the scope |

### In the search bar

| Keys | Action |
|---|---|
| `Enter` | run the search |
| `↓` / `↑` | move through the suggestions that appear as you type `from:`, `to:`, `cc:` or `in:` |
| `Enter` or `Tab` | take the highlighted suggestion (Enter runs the search only when no suggestion is highlighted) |
| `Esc` | close the suggestions |

### In dialogs and editors

| Keys | Action |
|---|---|
| `Esc` | close the dialog |
| `Ctrl+Enter` / `⌘+Enter` | save a note (message notes and case notes) |
| `Enter` in a tag name | commit the rename |

### In the palette

| Keys | Action |
|---|---|
| `↓` / `↑` | move through commands and completions |
| `Tab` | take the highlighted completion |
| `Enter` | run a command; for a chain, preview and then do it |
| `Ctrl+Z` / `⌘+Z` | after a chain ran: undo all of it |

### On the timeline and the splitters

| Keys | Action |
|---|---|
| `←` `→` (or `↑` `↓`) on the timeline | move between the months that have mail |
| `Home` / `End` on the timeline | first and last month |
| `Enter` on the timeline | choose the month |
| `←` `→` on a splitter | move the divider between panes by 16 pixels (hold `Shift` for 64); `Home` and `End` go to the smallest and largest size |

### In this Help

| Keys | Action |
|---|---|
| `?` | open Help from anywhere in the mail view |
| `Esc` | close it |
| `Tab` | move between the page list, the filter and the page |

On a phone there is no keyboard: use the **?** button next to the search bar.
