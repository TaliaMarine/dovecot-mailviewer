# Deploying Franking in the homelab cluster

Franking runs in the Kubernetes cluster that is managed from `homelab-argocd-state`, the way the other applications of the
homelab do: a chart published to `oci.tusca.be`, an Authentik application, a route on the default gateway, and a one-line
`version:` bump in the state repository.

```
this repository ──CI (build.yaml)──▶ oci.tusca.be/franking, franking-worker, franking-chart:<version>
                                         │
homelab-argocd-state/applications/franking  (kustomization.yaml: version: <version>)  ──Argo CD──▶ namespace franking
```

## What runs

| Part | What | Image |
|---|---|---|
| `franking-web` | the API and the web app, role `api` | `oci.tusca.be/franking`, distroless, one binary |
| `franking-worker` | the sync, the text and OCR jobs and the scheduler, roles `worker,scheduler` | `oci.tusca.be/franking-worker`: the same binary, with poppler and tesseract (eng, nld, fra, deu) |
| `franking-postgres` | a CloudNativePG cluster of its own, with pgvector | Immich's image, for the same reason |
| `franking-master-key` | the key that wraps each person's data key, made once by the cluster's secret generator | |

The worker is the only pod that reads attachments, so it is the only one that carries the parsers; it can reach the mail
server and the database and nothing else. The web pods can also reach the sign-in provider through the gateway, and the
Internet for remote images (`networkPolicy.remoteImages`).

The cluster of the homelab has a shared PostgreSQL, but Franking makes a database and a role for each person, which needs
`CREATEDB` and `CREATEROLE` and extensions that the shared cluster's image does not carry, so it has its own.

## The first deployment, in this order

1. **Publish.** Push to this repository with `#publish` in the commit message (or run the Build workflow by hand). It
   tests, builds both images for amd64, and pushes the chart. The version is in the run's summary.
2. **The Authentik application**, before the first sync (its id goes into the values):
   `hlctl ak create app franking --callback https://franking.tusca.be/auth/callback --group homelab-admins`
   It prints the client id; `hlctl ak health` lists it again.
3. **The state repository.** Copy `deploy/argocd/franking/` to `applications/franking/`, put the published version in
   `kustomization.yaml` and the client id in `values.yaml`, commit and push. The application appears in a few minutes and
   syncs by itself. The database cluster takes a minute or two to come up; the pods wait for its Secret.
4. **Connect the mailbox.** Sign in at https://franking.tusca.be and give the mailbox (`guy.renard@tusca.be`) on the page
   that asks. The password is typed there and stored encrypted; it is in no file of any repository. The worker then reads
   every folder, then the text of every message, then the attachments, then OCRs what is left. `GET /api/v1/sync` says how
   far it is.
5. **Back the master key up**, somewhere that is not the cluster: `kubectl -n franking get secret franking-master-key
   -o jsonpath='{.data.master\.key}' | base64 -d`. Without it every person connects their mailbox again.

Later versions: `#publish #deploy` in a commit message publishes and bumps the state repository, once the GitHub App named
in `deploy.yaml` exists (`FRANKING_DEPLOY_CLIENT_ID` and `FRANKING_DEPLOY_PRIVATE_KEY` in the runner's environment).
Until then, change the `version:` line by hand.

## Measuring search quality in the cluster

The archive is in the cluster's database, so the gate of docs/spec/05 §8 runs in the worker pod, which has the database
URL and the master key already:

```
kubectl -n franking cp questions.yaml deploy/franking-worker:/tmp/questions.yaml
kubectl -n franking exec deploy/franking-worker -- /frk eval list -user you@example.com -query "ghent invoice"
kubectl -n franking exec deploy/franking-worker -- /frk eval search -user you@example.com -file /tmp/questions.yaml -out ""
```

The questions are private: they go from your machine to that pod's scratch directory and nowhere else, and are gone when the
pod is replaced.
