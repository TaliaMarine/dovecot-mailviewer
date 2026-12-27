# Databases: one control database, one database per user

Franking uses PostgreSQL in two layers (ISO-1):

| Database | Holds | Made by |
|---|---|---|
| **Control** (`FRK_DATABASE_URL`) | who the users are, sessions, the audit log, the job queue, and where each user's own database is | `frk migrate`, or at start |
| **One per user** (`frk_u<id>`) | that user's mailbox mirror, search index, and everything they own: trusted senders now, tags, lenses and notes later | the first time that user needs it |

A user's database has a role of its own with a random 256-bit password. The password is stored in the control database,
sealed under that user's data key (docs/ops/keys.md), so it follows the master key like every other secret. The role
cannot create databases or roles, cannot read other databases, and nobody but its owner may connect to its database.
Each database has a one-row `owner` table that is checked on every new pool and cannot be changed, so a mix-up of
credentials or of a restored dump ends in an error and never in somebody reading another person's mail.

## What the server account needs

The account in `FRK_DATABASE_URL` makes the roles and databases and the extensions in them, so it needs `CREATEROLE`,
`CREATEDB` and the right to create the extensions in `deploy`'s list (`pg_trgm`, `unaccent`, `btree_gin`, `citext`,
`pgcrypto`, `vector`, `ltree`). In development that is the `postgres` superuser. On CloudNativePG, give the application
user those rights (`CREATEDB`, `CREATEROLE`). Everything else the app does in a user's database is done as that user's own role.

An account that is not a superuser works, with two requirements that PostgreSQL 16 and later enforce:

- **The extensions.** `vector` is not a "trusted" extension, so only a superuser can create it. Make the extensions once, as
  the superuser, in a template database (`template1` is the usual one; the chart of this repository does it at bootstrap)
  and set `FRK_USERDB_TEMPLATE=template1`: each person's database is then copied from it with the extensions in place. The
  default, `template0`, is right for a superuser account.
- **Roles.** The account makes each person's role, so it administers it. Before it makes the database it grants itself that
  role with `SET` and `INHERIT` (it needs `SET` to create a database owned by the role, and `INHERIT` to connect to a
  database nobody else may connect to). It never re-states `REPLICATION` or `BYPASSRLS` in an `ALTER ROLE`, which such an
  account may not do; it checks instead that a role has none of the privileges it must not have, and refuses one that does.

## Settings

| Variable | Default | |
|---|---|---|
| `FRK_USERDB_PREFIX` | `frk_u` | Starts every database and role name (`frk_u12`). Several installations can share a server by using different prefixes. A database keeps the name it was made with if the prefix is changed later. |
| `FRK_USERDB_TEMPLATE` | `template0` | The database each person's database is copied from. Use a template that already has the extensions (such as `template1`) when the account is not a superuser. |
| `FRK_USERDB_MAX_CONNS` | `6` | Connections one user's pool may open. |
| `FRK_USERDB_REVOKE_SHARED` | `false` | Also stop every role from connecting to the server's shared `postgres` and `template1` databases. Only for a server that is Franking's alone: other applications may rely on that right. |
| `FRK_USERDB_BACKUP_ROLE` | *(empty)* | A role to grant `CONNECT` (nothing more) on the control database and every user database, so a backup system that reads with its own privileges (such as CloudNativePG's `pg_read_all_data`) can actually open the connection. Applied the next time each database is touched (provisioned or opened), not retroactively. |

At the first provisioning the control database is also closed to other roles (`REVOKE CONNECT ... FROM PUBLIC`).

In production, also let each role connect only to its own database in `pg_hba.conf`, for example
`host frk_u12 frk_u12 10.0.0.0/8 scram-sha-256`, and no other lines for those roles. Postgres lets any role read the
*names* of the cluster's databases and roles (`pg_database`, `pg_roles`), so a user can learn that other numbered
databases exist. That is the only thing they can learn.

## How a database is made

The first call for a user runs these steps under a Postgres advisory lock (so replicas can start together), and every
step can be repeated, so a crash halfway is finished by the next call:

1. record the database name, the role name and the sealed password in the control database;
2. create the role, or set its password to the recorded one;
3. create the database, owned by that role, and take every right away from everyone else;
4. create the extensions (as the server account);
5. run the user schema's migrations as the user's own role;
6. check or write the `owner` row, then mark the record ready.

## Backups

Each database is backed up and restored on its own (`pg_dump` per database; with CloudNativePG, the cluster backup
holds them all). `user_databases` in the control database lists them. The control database's backup together with the
master key is checked by `task drill:restore`, which also proves that every sealed database password opens.

In production, `FRK_USERDB_BACKUP_ROLE` is what lets a cluster-wide backup system read every database at all:
`REVOKE ALL ... FROM PUBLIC` above would otherwise refuse it the connection the same as anyone else's, no matter what
table-level grants it holds. The chart's own CloudNativePG `Cluster` manifest makes the role (`pg_read_all_data`,
`bypassrls`, owns nothing) and sets this variable to its name; nothing here mints the role or reads a row, it only
opens the door.

**Not drilled yet:** restoring the users' own databases onto a *new* server, which also has to re-create their roles
(the app does this at the next call, from the recorded passwords) and put back their ownership. That belongs to the
production restore drill (P9, docs/spec/14 §4). Until then, treat a user's database as rebuildable mirror plus a small
amount of owned data (trusted senders), and back it up all the same.

## Erasing a user

`userdb.Manager.Drop` ends every connection, drops the database and the role, and forgets the record. The command that
uses it (`frk user purge`, with its audit tombstone) arrives with the admin features.
