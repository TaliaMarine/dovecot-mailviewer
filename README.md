# Franking

A read-only search and analytics viewer for a Dovecot mail archive. It never sends mail and never writes to IMAP.
The full specification is in [docs/spec](docs/spec/README.md).

**Status:** P0 (foundations) is done, including the container image and the key-rotation and restore drills. P1 is mostly built: sign-in, connecting a mailbox, and reading it live over IMAP (folders, messages, attachments), read-only by construction. Remote images are blocked until you load them, and load through the server so the sender never sees you. Search and the index come next. See [docs/spec/20-phases.md](docs/spec/20-phases.md).

## Try the preview without any backend

The main screen on generated sample mail (12,000 messages), with no sign-in:

```sh
task web:demo       # http://localhost:5174
```

Things to try: type `from:acme.be date:2025 ` in the search bar, drag or use the arrow keys on the thin timeline
beside the list, press `j`/`k`/`m`/`?`, switch the layout and theme, and narrow the window to phone width.

## Dev stack

Postgres 18 + pgvector, Dovecot 2.4, Authentik and headless Chromium, all on `127.0.0.1`. Needs Docker and Python 3.
The first start pulls images and takes a few minutes. After that it is ready in about a minute.

```sh
task dev:up      # creates deploy/dev/.env, a TLS cert and the Dovecot passwd file, then starts everything
task seed        # loads 10,000 messages for alice and 300 for bob (about 30 s), then verifies them
task dev:check   # signs alice, bob and carol in through Authentik, and logs them in to Dovecot
```

| What | Where |
|---|---|
| Authentik | http://localhost:9000 (admin `akadmin`, password `AUTHENTIK_BOOTSTRAP_PASSWORD` in `deploy/dev/.env`) |
| Dovecot IMAPS | `localhost:1993` with `deploy/dev/certs/tls.crt` as the trusted certificate |
| Postgres | `localhost:55432`, user `postgres`, password `pw`, database `frk` |
| Chromium (DevTools) | http://localhost:9222 |

The three users and what they are for (passwords are in `deploy/dev/.env`, as `DEV_LOGIN_<NAME>` for Authentik and
`DEV_IMAP_<NAME>` for the Dovecot mailbox):

| User | Authentik group | Expected in the app |
|---|---|---|
| `alice` / `alice@franking.test` | `mail-users` | a normal user |
| `bob` / `bob@franking.test` | `mail-admins` | an admin |
| `carol` / `carol@franking.test` | none | the "not allowed" page |

OIDC client for the app: client id `franking-dev`, secret `FRANKING_OIDC_CLIENT_SECRET` in `deploy/dev/.env`,
issuer `http://localhost:9000/application/o/franking/` (use `localhost`, not `127.0.0.1`: Authentik derives the issuer
from the request host), redirect `http://localhost:8080/auth/callback`.

## Run the app with real sign-in

```sh
task dev        # the backend on :8080: migrates, starts the workers, signs in through Authentik
task web:dev    # the frontend on http://localhost:5173 (proxies /api and /auth to the backend)
```

Open http://localhost:5173 and sign in as alice, bob or carol (passwords in `deploy/dev/.env`). The first time, the app
asks you to connect your mailbox: enter `alice@franking.test` (or bob's) with the mailbox password `DEV_IMAP_ALICE` (or
`DEV_IMAP_BOB`) from the same file. Then you are reading the seeded mailbox live over IMAP. Nothing you do here changes it:
the app only reads, and a test fails the build if any code could do otherwise. Search, lenses and the timeline arrive with
the index (P2). Remote images stay blocked: "Load images" fetches them through the server for one message, and
"Always load images from…" remembers a sender.

| Check | What it proves |
|---|---|
| `task guard` | the read-only guard: fails if any code could change a mailbox, or a message frame could run scripts |
| `task test` | Go tests, including Postgres, the sign-in suite against a fake IdP, and the mail suite against the seeded Dovecot |
| `task web:test` | frontend type check, lint and unit tests |
| `task e2e` | the UI in demo mode, with axe accessibility checks |
| `task e2e:stack` | a real browser: sign-in through Authentik, connecting a mailbox, reading mail, hostile messages, downloads |
| `task app:check` | the app against the real Authentik: refresh, removal from a group, logout, back-channel logout |
| `task dev:check` | the stack itself: OIDC sign-in and IMAPS logins |
| `task e2e:embedded` | the same browser suite against `bin/frk`, the binary that serves the built-in web app under its production page policy |
| `task image:check` | builds the container image and runs it the way production does: read-only, non-root, no capabilities; healthy, quiet, stops cleanly |
| `task drill:restore` | the restore drill: dump, restore into a fresh database, prove the data and the master key open it, rotate the key on the copy |
| `task drill:keys` | the key-rotation procedure on throw-away databases, as tests |

`task dev:reset` deletes all dev data. Everything under `deploy/dev` that holds secrets is gitignored.

## Backend

Requires Go 1.27, Docker and [Task](https://taskfile.dev).

```sh
task test      # starts Postgres 18 + pgvector in Docker, runs all Go tests
task dev       # migrates and serves on :8080
task gen       # regenerates api/openapi.yaml and the TypeScript client
task web:test  # frontend type check, lint, unit tests
task e2e       # Playwright + axe
```

```sh
task build     # bin/frk: the server with the web app built in (one file)
task image     # the container image, franking:dev (docs/ops/image.md)
```

Master keys, rotation and the restore drill are in [docs/ops/keys.md](docs/ops/keys.md).

TypeScript stays on 6.x: `pnpm typecheck` fails if 7.x is installed.
