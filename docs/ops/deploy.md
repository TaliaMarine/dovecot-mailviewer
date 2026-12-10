# Deploying Franking in Kubernetes

Franking comes as two container images and a Helm chart, published to GitHub's registry by the Publish workflow
(`.github/workflows/publish.yml`):

| Artifact | What |
|---|---|
| `ghcr.io/<owner>/franking:<version>` | the web role (API and web app): distroless, one binary |
| `ghcr.io/<owner>/franking-worker:<version>` | the worker and scheduler roles: the same binary with poppler and tesseract (eng, nld, fra, deu) |
| `oci://ghcr.io/<owner>/charts/franking` | the chart; its version is the images' version |

Publish by running the workflow with a version (`X.Y.Z`), or by pushing a tag `vX.Y.Z`. An ordinary push builds and tests,
and publishes nothing. If the cluster cannot pull the packages anonymously, make them public in the repository's package
settings, or give the chart's pods an image pull secret.

## What the chart makes

| Part | What |
|---|---|
| `<release>-web` | the API and the web app, role `api` |
| `<release>-worker` | the sync, the text and OCR jobs and the scheduler, roles `worker,scheduler`; one pod, a scratch `/tmp` |
| `<release>-postgres` | a CloudNativePG cluster of its own, with pgvector (`postgres.enabled: false` and `postgres.existingSecret` use your own) |
| `<release>-master-key` | the key that wraps each person's data key, made once by the cluster's secret generator |
| route, network policies, service monitor | optional, by values |

The worker is the only pod that reads attachments, so it is the only one that carries the parsers; with the network policies
on, it can reach the mail server and the database and nothing else.

Each person gets a database and a role of their own, so the application's database role has `CREATEDB` and `CREATEROLE`, and
the extensions are made by the superuser in the application database and in `template1`. A shared PostgreSQL that cannot
grant those is not enough: that is why the chart brings its own.

## Values you must give

```yaml
publicURL: https://franking.example.com
oidc:
  issuerURL: https://idp.example.com/application/o/franking/   # an OIDC provider with a PUBLIC client (PKCE, no secret)
  clientID: <the client's id>
  adminGroups: [mail-admins]                                   # members of these groups may sign in, as administrators
imap:
  addr: mail.example.com:993
```

Everything else has a default (`values.yaml` lists it). The redirect URI of the client is `<publicURL>/auth/callback`.
Turn on `networkPolicy` (Cilium) and give it the namespaces and labels of the ingress, the identity provider and the mail
server, and `route` (Gateway API) with a host and its parents, as the cluster needs.

## First start

1. Install the chart. The database cluster takes a minute or two; the pods wait for its Secret.
2. Sign in, and give the mailbox on the page that asks. The password is typed there and stored encrypted; it is in no file
   of this repository. The worker then reads every folder, then the text of every message, then the attachments, then OCRs
   what is left. `GET /api/v1/sync` says how far it is.

## The master key

The generated key is the one secret the database backup does not hold (docs/ops/keys.md). **Losing it is recoverable but
not free.** Every stored mailbox password and every person's data key becomes unreadable, and sign-in for an existing
person stops at "unwrap data key". Recovery is to erase that person's stored secrets and database and start again:
`frk keys reset -user <email>` (see docs/ops/keys.md). What is lost is what Franking itself owns in that person's database
(lenses, ignore rules, read state); the mail index is rebuilt from the server by the next sync, and the mailbox password is
typed again. If that is acceptable, nothing about the key needs backing up; if it is not, copy the key out of the Secret
(`kubectl get secret <release>-master-key -o jsonpath='{.data.master\.key}' | base64 -d`) into your secret store.

## Exports

The web pod runs the `export` role beside the `api` role (`FRK_ROLES=api,export`): it fetches the messages of an export from the
mail server, writes the file under `FRK_EXPORT_DIR` (`/exports`, a scratch volume of `export.size`), and serves the download
itself, so the file has to be on the disk of the pod that serves it. Files are kept for `export.ttl` (72 hours) and a restart of
the pod loses them; the person can write them again. `export.maxMessages` is the most messages one export may hold. Keep the
`export` role in the same process as `api`.

## Measuring search quality in the cluster

The gate of docs/spec/05 §8 runs in the worker pod, which has the database URL and the master key already:

```
kubectl cp questions.yaml <namespace>/<worker pod>:/tmp/questions.yaml
kubectl -n <namespace> exec deploy/<release>-worker -- /frk eval list -user you@example.com -query "invoice"
kubectl -n <namespace> exec deploy/<release>-worker -- /frk eval search -user you@example.com -file /tmp/questions.yaml -out ""
```

The questions are private: they go from your machine to that pod's scratch directory and nowhere else, and are gone when the
pod is replaced.
