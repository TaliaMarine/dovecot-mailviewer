# Keys: backup, rotation and the restore drill

Franking stores a few secrets: each person's Dovecot mailbox password, and the tokens it needs to keep their sign-in
fresh. They are encrypted (AES-256-GCM) with a **data key** that belongs to that person. The data key is stored
**wrapped** by one **master key**, which lives only in a file the server reads at start (`FRK_MASTER_KEY_FILE`).

```
master key (a file)  ──wraps──▶  each user's data key (user_secrets.wrapped_dek)  ──encrypts──▶  mailbox password, tokens
```

Two consequences decide everything below:

- **The database backup alone is not enough.** Without the master key, every stored mailbox password is unreadable
  and each person must connect their mailbox again. Back the master key up separately from the database, in a place
  with its own access rules.
- **Rotating the master key only re-wraps the data keys.** The data keys, and so everything encrypted with them, do
  not change. Nobody has to re-enter anything.

Nothing in these commands ever prints a key, a password or a token. Output names users by number and keys by a short id.

## The commands

All of them read `FRK_DATABASE_URL` and the key settings from the environment, like the server does.

| Command | What it does |
|---|---|
| `frk keys generate` | Prints a new random key to stdout. Redirect it into a file: `frk keys generate > master.key && chmod 600 master.key` |
| `frk keys status` | Counts the stored data keys per master key, and says whether the old key can be removed |
| `frk keys rotate` | Re-wraps every data key that is not under the current key. `-n` only reports what it would do |
| `frk keys verify` | Opens every data key and every stored mailbox password. It exits non-zero if any cannot be opened |

## Rotating the master key, without downtime

Do this when the key may have been exposed, when someone who knew it leaves, or on a schedule you choose.

1. **Make a new key** and store it with the same care as the old one (and back it up before going on):
   `frk keys generate > new.key`
2. **Roll the servers onto both keys.** `FRK_MASTER_KEY_FILE` points at the *new* key, and
   `FRK_MASTER_KEY_PREVIOUS_FILES` lists the old one (comma-separated if there have been several). Everything sealed
   under the old key still opens. Everything new is sealed under the new key. Servers that have not restarted yet
   keep working on the old key until they do.
3. **Check:** `frk keys status` shows the users still under the previous key.
4. **Re-wrap:** `frk keys rotate`. It is safe to run twice, safe to interrupt, and safe while the app is in use: each
   user is one update that is written only if their row has not changed since it was read. A row that changed in
   between is counted and left for the next run. If any key cannot be opened, the command lists the users, leaves
   those rows exactly as they were, and exits non-zero.
5. **Prove it:** `frk keys status` ends with *"Nothing is under a previous key"*, and `frk keys verify` passes.
6. **Retire the old key:** empty `FRK_MASTER_KEY_PREVIOUS_FILES` and roll the servers again. Keep the old key file
   for as long as any backup of the database made before step 4 might be restored (a restored old backup still
   needs the old key; `FRK_MASTER_KEY_PREVIOUS_FILES` can bring it back in).

`frk keys status` never suggests removing the old key while any data key is under a key the server does not have.

Short-lived values sealed with the master key (the sign-in cookie, image links) are not re-wrapped: they expire on
their own within minutes, and they keep opening during step 2 and 3.

## The restore drill

A backup is only worth something if a restore from it has been seen to work. `task drill:restore` does the whole
thing against the dev database, in a few seconds, and fails loudly at the first thing that is wrong:

1. dumps the dev database and restores it into a fresh one;
2. checks that the restored data matches the original (users, secrets, trusted senders, audit rows, schema version);
3. runs `frk keys verify` on the restored copy: the backup together with the master key is enough to read every
   stored mailbox password;
4. starts the app on the restored copy with migrations switched off, and waits for `/readyz`;
5. **negative control**: a different master key must be refused. This proves the check can fail, and that the key is
   part of what a backup has to include;
6. **rotates the key on the restored copy**, using the real data, and shows that the old key no longer opens it and
   the new key alone opens everything.

It refuses to run on a database with no stored mailbox password, because it would then prove nothing (`task e2e:stack`
leaves alice and bob connected).

`task drill:keys` runs the rotation procedure on throw-away databases as tests, including the awkward cases: keys
that cannot be opened, a row changed while the rotation runs, a restart halfway.

In production the same drill is run against a restored CloudNativePG backup (P9, docs/spec/14 §4). The steps to prove
are the ones above.

## When the master key is lost

The data keys cannot be recovered, so every stored mailbox password and token is unreadable. Nobody's mail is lost:
Franking never keeps the mail itself in a form that depends on this key, and Dovecot still holds it. What people lose
is the stored connection: each person has to connect their mailbox again with their Dovecot password.

A supported way to start over with a new key (`frk keys reset`: clear the unreadable secrets and the sessions that
depend on them, keep the accounts) is **not built yet**. Until it is, keeping the master key backed up is the
recovery plan, which is why the restore drill treats the key as part of the backup.
