# 30 — Grill questions

Status: answered questions are marked ✅ and recorded in 31-decisions.md, which is authoritative. Where a question is answered, the text below is kept for the reasoning, not as an open item.

These are the decisions the spec can't make for you. Each has a **default** (what the spec currently assumes) and **why it bites** (what goes wrong if we guess). Answer in any order, but ⚑-marked questions block P0/P1. The spec chapters reference them as `G-xx`.

---

## A. Product and scope

**G-01: What is it called?** ✅ *Answered: Franking.* See 31-decisions.md.
The original working name, "Postmark", collided with the transactional email service of the same name. Options considered were Franking, Sortery, Letterbox, Dovetail and Hindsight. The name is used in the binary (`frk`), the token prefix (`frk_pat_`) and the cookie (`__Host-frk_session`). Trademark and domain checks are still to do.

**G-02: Is "viewer" a permanent identity, or will it ever compose and send?** ⚑
Sending brings SMTP, drafts, identities, a composer, and Sent-folder consistency, and it changes the security model (exfiltration by sending).
*Default:* never send. "Reply" opens the user's own client through `mailto:` with `In-Reply-To` set, or copies a quoted reply.

**G-03: How much may the app change on the IMAP server?** ⚑
The options run from read-only forever, to flags and keywords only, to flags plus move/archive, to also delete-to-Trash.
*Default:* read-only through P2. Flags and keywords from P3. Move/archive opt-in per deployment. Never expunge.
*Why it bites:* Dovecot ACLs, the undo design and user trust all depend on this, and "viewer" users may be shocked if a click moves mail.

**G-04: Which persona wins when they conflict: archivist, investigator or analyst?**
Cases and chain of custody (investigator) versus reports (analyst) compete for P3/P7 capacity.
*Default:* archivist first (search), then investigator (cases/export), then analyst.

**G-05: What scale is real?** ⚑
We need the number of users, the largest mailbox (messages and GB), total storage, and messages per day per user.
*Default:* 200 users × up to 1M messages.
*Why it bites:* partitioning, the embedding budget, the GPU size and the PG sizing guide all hang on this. 20 users × 50k messages is a very different (much simpler) product.

## B. Identity and Dovecot

**G-06: Which IdP, which claim carries groups, and one issuer or several?** ⚑
Keycloak, Authentik, Zitadel, Entra ID and Dex all differ. Entra emits group *GUIDs* and has a group-overage limit, and Keycloak nests realm/client roles.
*Default:* a single issuer, with the `groups` claim configurable as a JSONPath.

**G-07: Which credential mode will you actually run, and is Dovecot already configured for OAuth2?** ⚑
We also need the Dovecot version (2.3 or 2.4 changes the config syntax) and the passdb backend (LDAP, SQL, passwd-file).
*Default:* `oauthbearer` with local JWT validation on Dovecot 2.4, and a master user plus read-only global ACL as a documented fallback.
*Why it bites:* with OAUTHBEARER, background sync dies the moment a refresh token expires, so what is your IdP's offline-token lifetime? With master, the app holds a key to every mailbox.

**G-08: Is an admin automatically a mail user?**
Some operators have no mailbox. Some admins expect their own mail.
*Default:* `admin_is_user: false`. An admin needs both groups to read their own mail.

**G-09: Do you want break-glass access to another user's mail at all?**
Works councils, GDPR, and internal policy may forbid it outright, or may require four-eyes approval.
*Default:* not built until P8, and off by default when built. If the answer is "never", we delete the feature from the spec, and saying so in the docs becomes a trust feature.

**G-10: How far should Dovecot administration go?**
Dovecot-Admin (the reference) managed users, passwords, aliases and domains by editing files. We currently expose only *operational* doveadm commands (who, kick, quota, fts rescan/index, force-resync).
*Question:* do you also want account management, which depends entirely on your passdb (LDAP? SQL?), quota *setting*, or Sieve rule management?
*Default:* operational only. Account management belongs to the IdP/LDAP.

**G-11: Shared mailboxes, public namespaces, delegation?**
Dovecot ACL-shared folders (`shared/bob/Projects`) and public namespaces are common in teams.
*Questions:* should they be indexed? Indexed once or once per user who can see them? Should search include them? Should an assistant be able to see their boss's mailbox?
*Default:* show them live, don't index them in v1.
*Why it bites:* it breaks the "one user = one mailbox" isolation model and the RLS design.

## C. Data, sync and search

**G-12: Encrypt cached mail at the application level?**
Per-user keys would protect against DB dumps, but they kill Postgres FTS and vector search on that data (you can't index ciphertext).
*Default:* no application-level encryption of indexed text. Rely on disk/PG encryption. Secrets and the optional raw cache are encrypted.
*Alternative:* encrypt `raw_store` and `body_text`, and keep only tsvector and embeddings in clear. That is still leaky, since tsvectors reveal words.

**G-13: How much raw mail do we cache?**
The options are none (always fetch from IMAP), the last N days, or everything.
*Default:* none, plus an LRU of 2 GB per instance. Text, metadata and vectors are always stored.
*Why it bites:* full caching roughly doubles storage but makes exports and PDF bundles 10–50× faster and survives Dovecot outages.

**G-14: QRESYNC: wait, vendor, or contribute?**
go-imap v2 is beta and its client-side QRESYNC is an open PR (#757).
*Default:* ship on CONDSTORE + ESEARCH. Optionally help land #757 upstream, which is good citizenship and removes a fork.

**G-15: Is AGPL acceptable anywhere in the stack?**
ParadeDB `pg_search` gives real BM25 ranking, fuzzy matching and faster facets, but it's AGPL-3.0 and lags behind new Postgres majors.
*Default:* built-in FTS, with pg_search as an optional backend. Your answer depends on G-43 (our own licence).

**G-16: Postgres 18 or 19, self-run or managed?**
Managed services (RDS, Cloud SQL, Azure) usually have pgvector and ltree, but rarely pg_search, and they have their own lag on major versions.
*Default:* PG 18 self-run in the dev stack, with PG 19 certified in P9.

**G-17: When mail is deleted on the server, what happens to cases, notes and reports that reference it?**
This is a real tension:
- privacy and "the IMAP server is the truth" say purge;
- an investigation case or a snapshot report says preserve.

*Default:* annotations of expunged messages become tombstones (metadata + hash, no body). A *frozen case* keeps an encrypted copy of the raw messages only if the user explicitly froze it before deletion.
*Question:* acceptable, or is any retention beyond the server a policy violation for you?

**G-18: How much attachment content do we read?**
- In-process Go extraction handles pdf text, docx and xlsx.
- An Apache Tika sidecar (Java, heavy) covers almost everything.
- OCR for scanned PDFs and images (tesseract or a vision model in llama.cpp) has a large CPU cost.

*Default:* in-process extraction. Tika and OCR are optional and off.
*Why it bites:* "find the invoice" often means *the invoice is a scanned PDF*.

**G-19: Should the folders people already made teach the AI?** (creative)
Years of hand-filing are labelled training data. We could bootstrap a user taxonomy from the existing IMAP folder tree and use it as few-shot examples, so the AI files new mail "the way you used to".
*Default:* offered as a one-click "Turn my folders into a taxonomy" in P6. Yes or no?

## D. AI

**G-20: What hardware runs llama.cpp?** ⚑
We need the GPU model(s) and VRAM, whether it's shared with other workloads, and whether CPU-only must be supported.
*Default assumption:* one 24 GB GPU for chat and rerank, and CPU for embeddings.
*Why it bites:* it decides whether `chat.smart` is 8B or 32B, whether 200 users can have live briefings, and how long a 1M-message backfill takes (days versus weeks).

**G-21: Which models, and which languages must they handle well?**
Confirmed: English only. Mail in other languages still gets indexed lexically, but models are chosen for English quality.
*Default:* admin-configurable roles, and the eval harness decides. Do you already have model preferences or a licence policy (e.g. no non-commercial licences)?

**G-22: How far back do we embed and classify?**
Embedding 1M messages per user × 200 users is a lot of compute.
*Default:* embed the last 5 years, classify on demand (reports) plus continuously for new mail, and run the backfill only at night. Older mail stays lexically searchable.

**G-23: Share AI work across users when the content is identical?**
A newsletter sent to 200 users gets embedded and classified 200 times. Deduplicating saves compute, but it reveals "someone else received this" through timing and cache hits.
*Default:* off. Maybe on for `List-Id` mail only?

**G-24: May AI results ever be written back to IMAP?**
Writing AI categories as IMAP keywords would make them visible in Thunderbird and on phones, but it also pollutes the server with machine guesses.
*Default:* only *accepted* classifications, only if the user turns mirroring on for that taxonomy.

**G-25: What language should AI output use?**
The options are the UI language or the email's language. A Dutch thread summarized in English for an English-UI user is helpful to some people and wrong for others.
*Default:* the UI language, with a per-briefing toggle.

**G-26: "Later maybe others": which, and is cloud ever allowed?**
Candidates are Ollama, vLLM and LocalAI (all OpenAI-compatible) and cloud APIs.
*Default:* any OpenAI-compatible endpoint. A cloud endpoint requires an admin flag, a per-user consent dialog, and a persistent "AI: cloud" indicator.
*Question:* should cloud be technically impossible instead (a compile-time build tag)?

**G-27: Do you want a conversational "talk to your mailbox" agent?**
That would be multi-turn, tool-using, and able to chain search → read → synthesize. The spec currently has *structured* AI features (NL search, briefings, synthesis) plus MCP, so external agents can already do this.
*Default:* no built-in chat agent in v1; MCP covers it. A built-in one is a P10 candidate.

## E. Analytics

**G-28: Are reports strictly personal, or can there be team/organisation analytics?**
"How long does our support team take to answer vendors?" needs aggregates across users. That's powerful, and a privacy and works-council minefield.
*Default:* strictly personal. A user may *share a snapshot* of their own report (aggregates only, no messages) with named colleagues.

**G-29: Do we convert currencies?**
Extracted amounts come in EUR, USD, GBP and more. Converting needs historical rates, which is an external data source that conflicts with an air-gapped deployment.
*Default:* no conversion. Sums are per currency.

**G-30: Report delivery by email?**
That needs SMTP just for notifications.
*Default:* in-app notifications only, plus webhooks.

## F. Export

**G-31: Do PDF exports need PDF/A, digital signatures, or legal-grade provenance?**
*Default:* standard PDF, plus a signed JSON manifest for case exports. PDF/A-2b is optional in P9.

**G-32: Should users be able to export their entire mailbox?**
It's the user's own data (portability), but a stolen session could exfiltrate everything in one click.
*Default:* allowed, rate-limited, audited, and above 10k messages it needs fresh re-authentication (OIDC `max_age`/`prompt=login`).

**G-33: Is chain of custody (hash manifests, signed bundles, `verify-export`) a real requirement or a nice-to-have?**
If real, we promote it to P3. If not, it moves to P9.

## G. MCP

**G-34: Which MCP clients must work on day one, and is `/mcp` reachable from the internet?**
Internet exposure needs OAuth 2.1 (P8). Personal access tokens over the internet are a phishing magnet.
*Default:* PATs, intranet/VPN only, until OAuth resource-server mode lands.

**G-35: Can MCP clients change things?**
That covers tags, cases, and accepting classifications. An agent auto-tagging your mail is great until a prompt-injected email tells it to.
*Default:* `organize:write` is available but never pre-ticked, and `imap:write` needs admin enablement.

## H. UX

**G-36: Does the design direction fit?** ⚑
The spec proposes a "sorting room" direction:
- cool two-neutral palette, one "registered blue" accent;
- "franked red" reserved for unread and danger;
- "pending amber" for AI suggestions and staged actions, deliberately *not* AI-purple;
- Atkinson Hyperlegible Next throughout;
- no shadows, hierarchy-based radii;
- the timeline scrubber as the signature element.

*Question:* is there an existing brand or design system to follow instead? Shall we make a clickable prototype of the main screen before P1?

**G-37: Which languages at launch, and is RTL needed?**
*Default:* English only, LTR. Strings are externalised so other locales can be added later.

**G-38: Offline / PWA caching of recently opened mail?**
It's convenient on trains, and a risk on shared machines.
*Default:* off. Opt-in per device, encrypted with a session-bound key that is wiped on logout.

**G-39: How important is the phone?**
*Default:* reading and search are fully usable on mobile. Report building, taxonomy editing and admin are desktop-first.
*Question:* should mobile be first-class for review-queue triage (swipe approve/reject)?

**G-40: Which keyboard scheme?**
The options are Gmail-compatible (default), vim-flavoured, or presets for both. Do some of your users come from Outlook (Ctrl-based shortcuts)?

**G-41: Is it acceptable to rely on Vuetify *labs* components?**
`VCommandPalette` and `VHeatmap` are labs components, so their APIs may change between minors.
*Default:* use them behind wrappers, with reka-ui as the fallback.

## I. Engineering

**G-42: Code-first (Huma, spec generated from Go) or spec-first (ogen, Go generated from OpenAPI YAML)?**
*Default:* Huma. Choose ogen if API design reviews happen on YAML before code.

**G-43: What licence will this project have?** ⚑
It affects G-15 (AGPL pg_search), contributor expectations, and whether vendors can embed it. SnappyMail is AGPL; oxi and Rav are MIT. River is MPL-2.0, which is fine either way.
*Default:* AGPL-3.0 for a self-hosted product. Apache-2.0 if you want adoption by vendors.

**G-44: Team size and target date?**
The phase sizes assume one senior full-stack engineer, which puts P0–P7 at about 9–12 months. With two engineers (backend/frontend split), P2 and P5 parallelize well.

**G-45: Where will it eventually run?**
Kubernetes (Helm later), plain Docker or Podman, or air-gapped. Air-gapped forbids remote fonts (we self-host anyway), currency rates, and model downloads from Hugging Face at runtime.
*Default:* containers, no internet egress required at runtime.

---

## Provocations

**P-1:** If you could ship only one signature feature in v1, would it be **the timeline scrubber**, **the AI report wizard** or **the chained command palette**? (It tells us where to spend polish.)

**P-2, pre-mortem:** it's late 2027 and people quietly went back to Thunderbird. Which explanation is most plausible for *your* users?
- (a) The first sync took days.
- (b) The AI was wrong once in an embarrassing way, and trust never recovered.
- (c) They couldn't reply.
- (d) Search was great, but they never thought to use it, because they still navigated folders.

Each answer implies a different mitigation: progressive sync, confidence UX, a reply hand-off, or a folder-first onboarding that *teaches* lenses.

**P-3:** Should the app ever suggest **deleting or unsubscribing** ("You've ignored 4,300 mails from these 12 newsletters")? It's useful, but it's the first step from "viewer" to "manager".

**P-4, time travel:** would "show my mailbox as it was on 1 March 2024" (which messages existed and how they were filed) be valuable? It's cheap if we keep location history in sync tombstones, and impossible if we don't decide now.

**P-5, collaborative cases:** an audit team builds one case from several people's mailboxes, each member contributing their own messages. It's very useful for the investigator persona, and it breaks the one-user isolation model. Is that never, later, or a must?

**P-6, the inverse inbox:** a home screen that shows not mail but **what changed in your world**: new threads with VIPs, open questions aimed at you, invoices over €1,000 this week, a lens that suddenly spiked. Is that the default landing page, or just a lens?
