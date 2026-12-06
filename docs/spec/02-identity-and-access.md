# 02 — Identity, access and Dovecot credentials

Two separate logins, on purpose:
1. **App sign-in** is through Authentik (OIDC). It decides who you are in Franking and whether you're a user or an admin.
2. **Mailbox login** is the user's own Dovecot login and IMAP password, typed once into the app and stored encrypted (G-07, G-07a). Authentik never talks to Dovecot.

## 1. OIDC sign-in (Authentik)

- **Flow:** Authorization Code + PKCE (S256). The app is a confidential client. The backend handles the flow, and the SPA never sees IdP tokens (BFF pattern).
- **Library:** `github.com/coreos/go-oidc/v3` + `golang.org/x/oauth2`.
- **Discovery:** `OIDC_ISSUER_URL`, a single issuer (G-06). A user's identity key is `(iss, sub)`, never the email address.
- **Scopes:** `openid profile email offline_access`. Authentik puts the `groups` claim in the `profile` scope, so no separate `groups` scope is requested (verified, 31 DEV-5). `offline_access` lets the app re-check group membership without asking the user to sign in again.
- **Session:** server-side, in Postgres (`sessions`, control database). The cookie `__Host-frk_session` is opaque (256-bit random, stored as SHA-256), `HttpOnly; Secure; SameSite=Lax; Path=/`. Idle timeout 8 h and absolute timeout 7 d, both configurable. Over plain `http` (local development only, since Safari rejects Secure cookies on localhost) the cookie is `frk_session` without `Secure`. The scheme of `FRK_BASE_URL` decides. Every sign-in creates a new session and ends the previous one (no session fixation). The ID token and refresh token are stored sealed with the user's data key.
- **Sign-in state:** `state`, `nonce` and the PKCE verifier live in a sealed (master key), single-use, 10-minute cookie, not on the server, so any replica can finish a sign-in. `return` accepts only a path on this site. Every failure ends at the generic `/signin-failed` page; the reason goes to the log and the audit trail, never to the browser.
- **CSRF:** a per-session token, delivered by `GET /api/v1/me`, sent in the header `X-CSRF-Token` on every state-changing request, plus an `Origin` check (Fetch Metadata `Sec-Fetch-Site: same-origin` is accepted in its place). Rejections are audited. Every API operation requires a session unless it is explicitly marked public.
- **Logout (as built):** `POST /auth/logout` ends the session and returns the IdP's end-session URL (RP-initiated logout), which the SPA then visits. Authentik requires an `id_token_hint` there, so the stored ID token is used. For someone who was denied (no session), the denial leaves a sealed, single-use, 15-minute cookie holding that token, so "use a different account" can still end their IdP session. With Authentik the provider's invalidation flow must be `default-invalidation-flow`: the provider variant only shows a message and leaves the SSO session open (31 DEV-8). Original text follows. RP-initiated logout (`end_session_endpoint`). A back-channel logout receiver (`/auth/backchannel-logout`). Authentik 2026.8.6 supports it: its discovery document advertises `backchannel_logout_supported` and `backchannel_logout_session_supported` (checked on the dev stack). If a later deployment lacks it, sessions simply end at their timeout.
- **Re-validation (as built):** groups are re-read with the stored refresh token when they are older than `FRK_GROUPS_RECHECK` (default 15 min), at the next request. Removal from every allowed group ends all of that person's sessions, and a role change is applied and audited. The refresh is serialised on the session row (`FOR UPDATE`), so concurrent requests, or replicas, never spend a rotating refresh token twice. If the IdP is unreachable the session continues for up to an hour past due, then ends (fail closed). A 4xx from the IdP ends the session at once.
- **Rate limits:** the sign-in endpoints have their own per-address limit (default burst 10, one more every 2 s). A refused browser navigation goes to the friendly `/slow-down` page, not to raw JSON.

## 2. Role mapping

```yaml
auth:
  roles:
    claim: groups               # where the group names live in the ID token
    admin:  ["mail-admins"]     # any match → admin
    user:   ["mail-users"]      # any match → user
    deny_if_no_match: true      # no matching group → 403 page "Your account isn't allowed to use this app. Ask your administrator to add you to mail-users."
    admin_is_user: true         # decided (G-08): admins also get the own-mail features
```

Admins get their own mail, and only their own mail. The app has no feature for reading another user's mail, for any role (G-09). Admins who control Dovecot passwords can reach a mailbox outside the app; that is accepted and documented (ACC-1, 02 §9).

Permissions (RBAC is coded in Go, not data-driven, in phase 1):

| Permission | user | admin |
|---|---|---|
| Read own mail, search, lenses, tags, cases, reports | ✔ | ✔ |
| Export own mail (scoped, see 09) | ✔ | ✔ |
| Manage own tokens (MCP) | ✔ | ✔ |
| Use AI features | ✔ (per-user quota) | ✔ |
| View users, sync/index/AI status, audit log | | ✔ |
| Trigger resync, reindex, re-embed for a user | | ✔ |
| Dovecot operational commands (see 11) | | ✔ |
| Configure AI models, global taxonomy templates, AI quotas | | ✔ |
| Read another user's mail | ✘ (no exception) | ✘ (no exception) |

## 3. Connecting a Dovecot mailbox

After the first sign-in, the user is asked once to **connect their mailbox**:
1. They enter their Dovecot login (usually their mail address) and their IMAP password.
2. The app tests the pair with an IMAP login against the configured Dovecot host, over TLS.
3. On success, the password is encrypted and stored (§4). The user lands in the mailbox.

Rules:
- One Dovecot login per app account. A second mailbox is a separate app account, not supported in v1.
- The login is pre-filled from the `email` claim if `dovecot.login_prefill_claim` is set, but the user always confirms it.
- Wrong password: the step fails with Dovecot's own message. The passwd-file setup has no lockout by default (only `auth_failure_delay`), so the app's own back-off is the only guard against retry storms.
- Password changed on the mail side: background sync stops. The status chip reads "Mailbox login failed. Re-enter your password.", and the user is asked at the next visit.
- Admins see connection status (connected, failing since, last successful sync). Never the password.

**As built (P1).**
- `POST /api/v1/connection {login, password}` checks the pair against Dovecot over TLS (`imap.Dial`) and only then stores the password, sealed with the user's data key (purpose `imap-password`). `GET` reports `{connected, login, verified_at, failing_since}`, never the password. `DELETE` forgets the password and the login.
- A refusal is `422 mailbox-login-refused` carrying Dovecot's own text ("Authentication failed."). An unreachable or untrusted server is `502 mailbox-unreachable`. A bare password is never echoed: not in an error, not in a log, not in the audit trail, even when the request is malformed (the API never returns input in validation errors).
- Only a refusal about the credentials (`AUTHENTICATIONFAILED`, `AUTHORIZATIONFAILED`, `EXPIRED`, or a bare `NO`) counts as a wrong password. A refusal for another reason, such as Dovecot's connection limit per user and address, is `503 mailbox-server-busy` with the server's text, and marks nothing as failing. Counting it as a wrong password would lock a user out of a working mailbox.
- When the server refuses a stored password, `password_failing_since` is set and nothing contacts Dovecot again until the user re-enters it (`409 mailbox-login-failed`).
- Connect attempts are limited per user (5 in 5 minutes, in memory per process, so across replicas the limit multiplies; move it to the database when there is more than one replica).
- One login per account and one account per login (`409 mailbox-different`, `409 mailbox-in-use`).

## 4. How the app logs in to Dovecot

Single mode in v1: **stored IMAP password** (G-07). The `CredentialProvider` interface stays, so OAUTHBEARER or master-user login can be added later. Neither is built or documented as supported.

```go
type CredentialProvider interface {
    // Returns a SASL client ready for AUTHENTICATE, for the given user.
    SASL(ctx context.Context, u *User) (sasl.Client, error)
    // Whether background (offline) access is possible right now: a stored password and a last successful login.
    OfflineCapable(u *User) bool
}
```

- **Mechanism:** `AUTHENTICATE PLAIN` over TLS (IMAPS, or STARTTLS, required). SCRAM if Dovecot offers it.
- **Storage:** AES-256-GCM envelope encryption. A per-user data key encrypts the password, and a master key wraps that data key. The master key comes from `FRK_MASTER_KEY`, mounted as a Kubernetes Secret file. Rotation: `frk keys rotate` (as built: the new key is the primary and the old one is listed in `FRK_MASTER_KEY_PREVIOUS_FILES`, so everything keeps opening while the data keys are re-wrapped; the data keys themselves never change, so nobody re-enters a password. Procedure, drills and what to do on loss: docs/ops/keys.md).
- **Lifecycle:** the stored password serves sync, AI and interactive access. Only the user changes it, by re-entering it in the app.
- **Purpose tagging:** when Dovecot supports the `ID` command, fields `x-purpose=sync|ai|interactive` are sent, so Dovecot logs show why the app connected.
- **Audit:** every IMAP login is logged (`imap.login`, purpose, result). Passwords are never logged.
- **Failure handling:** repeated failed logins stop automatic retries for that user. The user is told, and sync resumes only after they re-enter the password. This stops the app from locking a mailbox out by retrying a wrong password.

### 4.1 Appendix (not used in v1): OAUTHBEARER and master-user reference config

Kept for reference, in case the deployment later moves to OAuth tokens or a master user. The grill session chose the stored password, so these are not supported defaults.

```
# OAUTHBEARER: Dovecot validates the IdP's JWTs locally
auth_mechanisms = plain oauthbearer xoauth2
oauth2 {
  openid_configuration_url = https://auth.example/application/o/frk/.well-known/openid-configuration
  introspection_mode = local
  issuers = https://auth.example/application/o/frk/
  username_attribute = preferred_username
}

# Master user
auth_master_user_separator = *
passdb master-file { master = yes  result_success = continue
  driver = passwd-file  passwd_file_path = /etc/dovecot/master-users }
```

- Reference docs: doc.dovecot.org/2.4.2 core/config/auth/databases/oauth2, …/auth/master_users, core/admin/doveadm.
- A master user is acceptable only with a read-only global ACL and an IP restriction. That is a documented risk, not a default.

## 5. API and MCP tokens (summary; details in 10-mcp)

- Personal access tokens: `frk_pat_<base62 32B>` with a CRC32 checksum suffix (secret scanners can detect them). Stored as SHA-256 plus a prefix for display. Each has scopes, an optional lens or mailbox restriction, an expiry (default 30 d, max set by admin), and `last_used_at`/IP.
- Tokens act **as the user** with a subset of the user's permissions. They can never exceed the user's role. When the user is deactivated or loses the role, the tokens stop working at once (checked per request).
- Background IMAP access for token use reuses the user's stored password through `CredentialProvider`.

## 6. Multi-user isolation (defence in depth)

0. **One Postgres database per user (ISO-1).** Each user's mail, derived data and user-owned state live in their own database with their own credentials. The application connects to a user's database only for requests made by that user. Deleting a user drops their database. Shared: the CloudNativePG cluster and the app code.
1. Every query is scoped by `user_id` at the repository layer (sqlc queries take `user_id` as the first param, lint-enforced).
2. **Postgres Row-Level Security** on all user-owned tables: `USING (user_id = current_setting('frk.user_id')::bigint)`. The app sets `SET LOCAL frk.user_id` per transaction. Admin and system jobs use a separate role with `BYPASSRLS`, used only by explicitly named code paths.
3. IMAP connections are per user, and pools are never shared across users.
4. AI prompt caches and embedding caches are keyed by content hash **and** user. Cross-user sharing stays off. With 5 users the benefit is small, so this is not worth revisiting (G-23 is effectively settled).

## 8. Strict separation between users

Each user's mail is theirs alone. Two users should behave like two separate apps that don't know about each other. This is a rule the design must satisfy, not only a goal, and the rule is tested (14 §5).

**Belongs to exactly one user:** mail and its derived data (embeddings, entities, classifications, briefings), categories and taxonomies, tags, cases, notes, lenses, reports and snapshots, ignore rules and exceptions, read state, personal access tokens, the stored IMAP password, IMAP connections, AI history, exports and their files, and the caches that hold any of these.

**Shared, and only infrastructure:** the application code, the database server and its schema, the llama.cpp server process, and the admin's infrastructure health view. Admin views never show a user's mail, labels, categories or search history, and admins can't act as another user.

**Not shared between users, by design:**
- no cross-user search, lenses, cases, reports or suggestions (P-5, G-28);
- no deduplication of AI work across users (G-23);
- no shared caches keyed only by content, since a cache hit could reveal that someone else has the same mail;
- logs carry the internal user id only, never subject lines or addresses.

**LLM prompt caching.** llama.cpp can reuse the key-value cache of a previous request when the prompt prefix matches. Across users that is a potential side channel: timing could show that another user has seen similar text. Requests for user content must disable prompt-cache reuse (the `cache_prompt` request option, to be verified at benchmark time). A shared process is acceptable, shared cache state is not.

**Isolation level** (open question, see 31): today this is logical isolation in one database with RLS (§6). A stronger option is one deployment per user, which gives each user a separate database, separate secrets and a separate process.

**Test.** A two-user property test: user A's rules, categories, tokens, cache entries and ignore state must have no observable effect on user B's results, counts, facets or timings.

## 9. Account administration and the password-reset caveat

- **Accounts are managed by `dovecot-usermanager`**, a separate application already in use. It creates, deletes and changes passwords for the `passwd-file` that Dovecot authenticates against, and it shows generated passwords once. Franking never writes that file. This closes the passdb question (G-07b).
- Franking and dovecot-usermanager share the identity provider (Authentik), the `groups` claim, and the cluster. They share nothing else. Franking's connect step only needs a valid Dovecot login.
- **The caveat (accepted, ACC-1).** Whoever can set a user's Dovecot password can log in as that user over IMAP and read their mail. The usermanager admin group can therefore read everyone's mail, This is accepted. It is not a Franking feature: the app has no way to read another user's mail, and this path goes through Dovecot directly. Franking can only make it visible:
  - the user's stored password in Franking stops working after a reset, so sync stops and the user is told their mailbox password changed;
  - Dovecot's own login log records every IMAP login, so a login from an unexpected client or time is detectable on the server;
  - the decision on whether admins may reset passwords is recorded as an open question (31).
