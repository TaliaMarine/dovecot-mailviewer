# The container image

One image holds the whole product: the Go server with the web app built into the binary. It has no shell, no package
manager and no files of its own beyond the binary, the CA certificates and the time-zone data of its base image
(`gcr.io/distroless/static-debian13:nonroot`). It runs as user 65532 and writes nothing to its filesystem: logs go to
stderr, state to Postgres, and secrets are read from mounted files.

## Build

```sh
task image                                   # builds franking:dev
docker build -f deploy/Dockerfile \
  --build-arg VERSION=1.2.3 --build-arg COMMIT=$(git rev-parse --short HEAD) -t franking:1.2.3 .
```

The build has three stages: the web app (type check, the TypeScript 6 guard, `vite build`), the server (with the web
app copied to `internal/webui/dist`, where it is embedded), and the final image. `deploy/Dockerfile.dockerignore`
lets only the source reach the builder: the dev secrets, the git history and local builds are never in the build
context. The web stage also takes `docs/help`: the in-app Help is those Markdown files, read by Vite at build time.

For development without the image, `task build` makes `bin/frk` the same way, and `task e2e:embedded` runs the
real-browser suite against it.

## Run

The settings are environment variables (`frk config print` shows the effective ones, with secrets hidden). Anything
secret can come from a file by adding `_FILE` to its name.

```sh
docker run --read-only --cap-drop ALL --security-opt no-new-privileges \
  -p 8080:8080 \
  -v /secure/master.key:/run/secrets/master.key:ro \
  -v /secure/database-url:/run/secrets/database-url:ro \
  -e FRK_MASTER_KEY_FILE=/run/secrets/master.key \
  -e FRK_DATABASE_URL_FILE=/run/secrets/database-url \
  -e FRK_BASE_URL=https://mail.example.org \
  -e FRK_OIDC_ISSUER_URL=https://idp.example.org/application/o/franking/ \
  -e FRK_OIDC_CLIENT_ID=franking -e FRK_OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc-secret \
  -e FRK_IMAP_ADDR=dovecot.internal:993 \
  franking:1.2.3
```

- **TLS** is the job of whatever sits in front (ingress, load balancer). Put the address of that proxy in
  `FRK_TRUSTED_PROXIES`, so the client address in `X-Forwarded-For` is believed and rate limits and the audit log see
  the real one. With an `https://` `FRK_BASE_URL` the server sends `Strict-Transport-Security`.
- **Migrations** run at start (`FRK_AUTO_MIGRATE`, on by default, under a database lock so replicas queue). To run
  them as a separate job, set it to `false` and run `frk migrate` first.
- **Probes:** `/healthz` (the process is up) and `/readyz` (the database answers). The image has a `HEALTHCHECK` that
  runs `/frk healthcheck`; Kubernetes should use the two paths directly.
- **Roles:** `FRK_ROLES` (`api`, `worker`, `scheduler`, or `all`) lets a replica serve only the API or only background
  work. Only the `api` role serves the web app.
- **The master key** must be readable by user 65532 and not writable by anyone else. A mounted Kubernetes Secret with
  `defaultMode: 0440` and `fsGroup: 65532` does that. The server refuses to start without the key, or with a key file
  anyone can write, before it touches the database.

## What the page is allowed to do

The server sends every response with `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`,
`X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy: same-origin` and a restrictive `Permissions-Policy`. The web app's
own page also carries a content security policy: scripts from this origin only, no `eval`, nothing may frame it,
images only from this origin or inline. Message bodies sit in a sandboxed frame with a stricter policy of its own
(docs/spec/12 §5). API answers carry `default-src 'none'`, so a JSON response can never be turned into a page.

Hashed files under `/assets/` are cached for a year and served gzip-compressed when the browser asks. `index.html`
is always revalidated, since it names the files of the current build. Files of the web app do not count against the
API's per-address rate limit.

## Prove it

`task image:check` builds the image if needed, then runs it the way production does and checks, in a few seconds:

- it runs as 65532, with a `HEALTHCHECK`, and holds no secrets, sources or dev files;
- it refuses to start without a master key, or with one anyone can write;
- on a **read-only root filesystem, with no capabilities and no new privileges**, with its secrets as mounted files, it
  migrates a fresh database, its own `HEALTHCHECK` turns green, it serves the web app (with its policy, compressed and
  cached) and the API (a JSON 404 for unknown paths, 401 without a session), and refuses to be written to;
- the running process really is uid 65532 with no capabilities and `NoNewPrivs` set (read from `/proc` by a second
  container sharing its process namespace);
- `docker diff` shows nothing created, changed or deleted, and no secret appears in the debug-level logs;
- `docker stop` ends it with exit code 0 (a clean shutdown, not a kill).

Not checked here: signing in from inside the container. The dev Authentik is reached as `localhost` from the browser
and cannot be from a container, so the sign-in flow is tested against the same code as a binary by `task e2e:embedded`
(the same server and web app, outside Docker).
