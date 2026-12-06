#!/usr/bin/env python3
"""Checks that the dev stack does what Franking's P1 will rely on. Standard library only.

  1. Authentik: for alice, bob and carol, run a real authorization-code + PKCE flow against the
     `franking` OIDC client, exchange the code, and check the ID token's issuer, audience and groups.
  2. Dovecot: each user logs in over IMAPS with their own password, and a wrong password is refused.

  3. With --app URL: the running Franking app, signed in through the real Authentik (see check_app).
  4. With --seeded (after `task seed`): the mailboxes hold what `frk seed` should have loaded, with the
     original dates preserved as INTERNALDATE, which the live list (SORT ARRIVAL) and year partitions rely on.

Run it after `task dev:up`. Exit status is non-zero if anything is off.
"""
import base64
import datetime
import hashlib
import http.cookiejar
import imaplib
import json
import os
import secrets
import ssl
import sys
import urllib.error
import urllib.parse
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
AUTHENTIK = "http://localhost:9000"  # must be "localhost": Authentik derives the issuer from the request host
CLIENT_ID = "franking-dev"
REDIRECT = "http://localhost:8080/auth/callback"
ISSUER = f"{AUTHENTIK}/application/o/franking/"
EXPECTED_GROUPS = {"alice": ["mail-users"], "bob": ["mail-admins"], "carol": []}

failures: list[str] = []


def load_env() -> dict[str, str]:
    env = {}
    with open(os.path.join(HERE, ".env")) as f:
        for line in f:
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                env[k] = v
    return env


def check(ok: bool, what: str) -> None:
    print(("  ok   " if ok else "  FAIL ") + what)
    if not ok:
        failures.append(what)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):  # noqa: D401 - stdlib hook
        return None


def b64url(b: bytes) -> str:
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


class Browser:
    """A cookie-keeping HTTP client that does not follow redirects, so each hop can be inspected."""

    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect)

    def call(self, url, data=None, headers=None, method=None):
        req = urllib.request.Request(url, data=data, headers=headers or {}, method=method)
        try:
            r = self.opener.open(req, timeout=20)
        except urllib.error.HTTPError as e:
            r = e
        # Header names are case-insensitive: Authentik sends them lower-case, Go canonicalises them.
        return (r.status if hasattr(r, "status") else r.code), {k.lower(): v for k, v in r.headers.items()}, r.read()

    def cookie(self, name):
        return next((c.value for c in self.jar if c.name == name), None)

    def executor(self, slug, query, payload=None):
        url = f"{AUTHENTIK}/api/v3/flows/executor/{slug}/?query={urllib.parse.quote(query, safe='')}"
        if payload is None:
            status, hdrs, body = self.call(url, headers={"Accept": "application/json"})
        else:
            # Authentik's own UI sends this header on every flow POST, taking the value from its CSRF cookie.
            status, hdrs, body = self.call(url, data=json.dumps(payload).encode(),
                                           headers={"Content-Type": "application/json", "Accept": "application/json",
                                                    "X-authentik-CSRF": self.cookie("authentik_csrf") or ""})
        # A completed stage answers 302 back to the executor (post-redirect-get). Some stages take two hops,
        # for example the login stage after the password. Follow them, with a bound.
        for _ in range(5):
            if not (status in (301, 302, 303) and "/api/v3/flows/executor/" in hdrs.get("location", "")):
                break
            status, hdrs, body = self.call(AUTHENTIK + hdrs["location"], headers={"Accept": "application/json"})
        try:
            return json.loads(body)
        except ValueError:
            raise AssertionError(f"flow {slug}: HTTP {status} {hdrs.get('location', '')[:100]!r} body {body[:120]!r}")

    def authentik_login(self, authorize_url: str, user: str, password: str, redirect_prefix: str) -> str:
        """Signs `user` in at Authentik, starting from an authorize URL, and returns the URL it finally redirects to
        (the client's redirect URI, carrying the code)."""
        # 1. Authorize -> redirected into the authentication flow.
        status, headers, _ = self.call(authorize_url)
        loc = headers.get("location", "")
        assert status in (301, 302) and "/if/flow/" in loc, f"authorize did not redirect to a flow: {status} {loc}"
        slug = loc.split("/if/flow/")[1].split("/")[0]
        query = urllib.parse.urlparse(loc).query

        # 2. Authentication flow: identify, then password.
        ch = self.executor(slug, query)
        for _ in range(8):
            comp = ch.get("component", "")
            if comp == "ak-stage-identification":
                ch = self.executor(slug, query, {"component": comp, "uid_field": user})
            elif comp == "ak-stage-password":
                ch = self.executor(slug, query, {"component": comp, "password": password})
            elif comp == "xak-flow-redirect":
                break
            else:
                raise AssertionError(f"unexpected stage {comp}: {json.dumps(ch)[:200]}")
            if ch.get("response_errors"):
                raise AssertionError(f"login failed: {ch['response_errors']}")
        assert ch.get("component") == "xak-flow-redirect", f"login did not complete: {json.dumps(ch)[:300]}"

        # 3. Authorize again, now signed in. Implicit consent ends in a redirect carrying the code.
        status, headers, _ = self.call(authorize_url)
        loc = headers.get("location", "")
        for _ in range(6):
            if loc.startswith(redirect_prefix):
                return loc
            if "/if/flow/" in loc:
                slug = loc.split("/if/flow/")[1].split("/")[0]
                query = urllib.parse.urlparse(loc).query
                ch = self.executor(slug, query)
                if ch.get("component") == "xak-flow-redirect":
                    loc = ch["to"]
                    if loc.startswith("/"):
                        loc = AUTHENTIK + loc
                    status, headers, _ = self.call(loc)
                    loc = headers.get("location", loc)
                    continue
                raise AssertionError(f"unexpected stage {ch.get('component')}: {json.dumps(ch)[:300]}")
            status, headers, _ = self.call(loc if loc.startswith("http") else AUTHENTIK + loc)
            loc = headers.get("location", "")
        raise AssertionError(f"never reached the redirect URI: {loc}")


def oidc_login(user: str, password: str, secret: str) -> dict:
    """Runs the OIDC code + PKCE flow as a client would, and returns the ID token claims for `user`."""
    b = Browser()
    verifier = b64url(secrets.token_bytes(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    params = urllib.parse.urlencode({
        "response_type": "code", "client_id": CLIENT_ID, "redirect_uri": REDIRECT,
        "scope": "openid profile email offline_access", "state": "s", "nonce": "n",
        "code_challenge": challenge, "code_challenge_method": "S256",
    })
    loc = b.authentik_login(f"{AUTHENTIK}/application/o/authorize/?{params}", user, password, REDIRECT)
    code = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query)["code"][0]

    # Token exchange, as the confidential client would do it.
    body = urllib.parse.urlencode({
        "grant_type": "authorization_code", "code": code, "redirect_uri": REDIRECT,
        "client_id": CLIENT_ID, "client_secret": secret, "code_verifier": verifier,
    }).encode()
    status, _, raw = b.call(f"{AUTHENTIK}/application/o/token/", data=body,
                            headers={"Content-Type": "application/x-www-form-urlencoded"})
    assert status == 200, f"token endpoint returned {status}: {raw[:200]!r}"
    tok = json.loads(raw)
    assert "refresh_token" in tok, "no refresh_token despite offline_access"
    payload = tok["id_token"].split(".")[1]
    return json.loads(base64.urlsafe_b64decode(payload + "=" * (-len(payload) % 4)))


def wait_for_blueprint(timeout: int = 180) -> bool:
    """Authentik reports healthy before its worker has applied our blueprint on a first start."""
    import time
    deadline = time.time() + timeout
    url = f"{ISSUER}.well-known/openid-configuration"
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=5) as r:
                if r.status == 200:
                    return True
        except Exception:
            pass
        time.sleep(3)
    return False


def check_oidc(env: dict[str, str]) -> None:
    print("Authentik OIDC (authorization code + PKCE)")
    check(wait_for_blueprint(), "the franking OIDC provider exists (blueprint applied)")
    for user, groups in EXPECTED_GROUPS.items():
        try:
            c = oidc_login(user, env[f"DEV_LOGIN_{user.upper()}"], env["FRANKING_OIDC_CLIENT_SECRET"])
        except Exception as e:  # report and carry on with the other users
            check(False, f"{user}: sign-in failed: {e}")
            continue
        check(c.get("iss") == ISSUER, f"{user}: issuer is {ISSUER}")
        check(c.get("aud") == CLIENT_ID, f"{user}: audience is {CLIENT_ID}")
        check(c.get("groups") == groups, f"{user}: groups claim is {groups} (got {c.get('groups')})")
        check(c.get("email") == f"{user}@franking.test", f"{user}: email claim")
        check(bool(c.get("sub")), f"{user}: has a stable sub")


def check_dovecot(env: dict[str, str]) -> None:
    print("Dovecot IMAPS")
    ctx = ssl.create_default_context(cafile=os.path.join(HERE, "certs", "tls.crt"))
    for user in EXPECTED_GROUPS:
        login = f"{user}@franking.test"
        try:
            m = imaplib.IMAP4_SSL("localhost", 1993, ssl_context=ctx)
            typ, _ = m.login(login, env[f"DEV_IMAP_{user.upper()}"])
            check(typ == "OK", f"{login}: logs in with the TLS certificate verified")
            typ, _ = m.select("INBOX", readonly=True)
            check(typ == "OK", f"{login}: can EXAMINE INBOX")
            m.logout()
        except Exception as e:
            check(False, f"{login}: {e}")
        try:
            imaplib.IMAP4_SSL("localhost", 1993, ssl_context=ctx).login(login, "not-the-password")
            check(False, f"{login}: a wrong password must be refused")
        except imaplib.IMAP4.error:
            check(True, f"{login}: a wrong password is refused")
    try:
        plain = imaplib.IMAP4("localhost", 1143)
        plain.login("alice@franking.test", "x")
        check(False, "plaintext IMAP must not be available")
    except Exception:
        check(True, "plaintext IMAP is not available (only IMAPS is published)")


def authentik_api(env, method, path, body=None):
    req = urllib.request.Request(f"{AUTHENTIK}/api/v3/{path}", method=method,
                                 data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Authorization": f"Bearer {env['AUTHENTIK_BOOTSTRAP_TOKEN']}", "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=20) as r:
        raw = r.read()
        return json.loads(raw) if raw else None


def user_pk_of_alice(env):
    return authentik_api(env, "GET", "core/users/?username=alice")["results"][0]["pk"]


def check_app(env: dict[str, str], app: str) -> None:
    """Drives the running app (started with FRK_BASE_URL=<app> and FRK_GROUPS_RECHECK=2s) through the real Authentik."""
    import time
    print(f"Franking app at {app}, signing in through Authentik")
    anon = Browser()
    status, _, _ = anon.call(f"{app}/api/v1/me")
    check(status == 401, "an anonymous request to /api/v1/me is refused")
    status, _, body = anon.call(f"{app}/api/v1/meta")
    check(status == 200 and b"Franking" in body, "/api/v1/meta is public")

    sessions: dict[str, Browser] = {}
    for user, groups in EXPECTED_GROUPS.items():
        b = Browser()
        status, hdrs, _ = b.call(f"{app}/auth/login?return=/m")
        loc = hdrs.get("location", "")
        check(status == 302 and loc.startswith(f"{AUTHENTIK}/application/o/authorize/") and "code_challenge_method=S256" in loc
              and "nonce=" in loc and "state=" in loc, f"{user}: /auth/login redirects to Authentik with state, nonce and PKCE S256")
        try:
            cb = b.authentik_login(loc, user, env[f"DEV_LOGIN_{user.upper()}"], f"{app}/auth/callback")
        except AssertionError as e:
            check(False, f"{user}: sign-in at Authentik failed: {e}")
            continue
        status, hdrs, _ = b.call(cb)
        landed = hdrs.get("location", "")
        if groups:
            check(status == 302 and landed == "/m", f"{user}: callback sends the browser to /m (got {status} {landed})")
            ck = next((c for c in b.jar if c.name == "frk_session"), None)
            check(ck is not None and ck.has_nonstandard_attr("HttpOnly"), f"{user}: the session cookie is HttpOnly")
            status, _, body = b.call(f"{app}/api/v1/me")
            me = json.loads(body) if status == 200 else {}
            want_role = "admin" if "mail-admins" in groups else "user"
            check(me.get("role") == want_role and me.get("email") == f"{user}@franking.test",
                  f"{user}: /api/v1/me says role={want_role} email={user}@franking.test (got {me.get('role')}, {me.get('email')})")
            check(bool(me.get("csrf_token")), f"{user}: /api/v1/me hands out a CSRF token")
            sessions[user] = b
        else:
            check(status == 302 and landed == "/denied", f"{user}: no group, so the callback sends the browser to /denied (got {status} {landed})")
            status, _, _ = b.call(f"{app}/api/v1/me")
            check(status == 401, f"{user}: has no session")

    # A real refresh against Authentik: the recheck interval is 2 s, so this refreshes (and rotates) the token.
    alice = sessions.get("alice")
    if alice:
        time.sleep(3)
        status, _, body = alice.call(f"{app}/api/v1/me")
        check(status == 200, "alice: still signed in after a real token refresh through Authentik")
        time.sleep(3)
        status, _, _ = alice.call(f"{app}/api/v1/me")
        check(status == 200, "alice: and after a second refresh with the rotated refresh token")

        # Remove her from mail-users in Authentik. Within one recheck she must lose access without signing out.
        users = authentik_api(env, "GET", "core/users/?username=alice")["results"]
        group = authentik_api(env, "GET", "core/groups/?name=mail-users")["results"][0]
        pk = users[0]["pk"]
        authentik_api(env, "POST", f"core/groups/{group['pk']}/remove_user/", {"pk": pk})
        try:
            time.sleep(3)
            status, _, _ = alice.call(f"{app}/api/v1/me")
            check(status == 401, "alice: access ends at the next re-check after she is removed from mail-users in Authentik")
        finally:
            authentik_api(env, "POST", f"core/groups/{group['pk']}/add_user/", {"pk": pk})

    # Back-channel logout, for real: an admin ends alice's Authentik session, Authentik calls the app, the app ends hers.
    alice = Browser()
    status, hdrs, _ = alice.call(f"{app}/auth/login?return=/m")
    try:
        cb = alice.authentik_login(hdrs.get("location", ""), "alice", env["DEV_LOGIN_ALICE"], f"{app}/auth/callback")
        alice.call(cb)
        status, _, _ = alice.call(f"{app}/api/v1/me")
        check(status == 200, "alice: signed in again for the back-channel logout check")
        # Filter on the user here rather than trusting a query parameter: an ignored filter would end everybody's
        # sessions, bob's included, and the app would (correctly) end his as well.
        alice_pk = user_pk_of_alice(env)

        def is_alices(sess):  # strict: a session whose owner cannot be identified is never touched
            u = sess.get("user")
            return (isinstance(u, dict) and (u.get("pk") == alice_pk or u.get("username") == "alice")) or u == alice_pk
        everything = authentik_api(env, "GET", "core/authenticated_sessions/?page_size=200")["results"]
        alices = [x for x in everything if is_alices(x)]
        # Only the session this run just created, and any made in the minutes around it. Earlier runs leave their
        # Authentik sessions behind (dozens after a day of browser tests), and ending them all at once queues one
        # back-channel call each in Authentik's worker: the one that matters then waits behind them. Times are
        # compared with each other, never with this machine's clock.
        def when(x):
            return datetime.datetime.fromisoformat(x["last_used"].replace("Z", "+00:00"))
        newest = max((when(x) for x in alices), default=None)
        mine = [x for x in alices if newest is not None and newest - when(x) <= datetime.timedelta(minutes=5)]
        others = len(everything) - len(mine)
        print(f"       (ending {len(mine)} of alice's {len(alices)} Authentik sessions, the ones used in the last minutes; leaving {others} others alone)")
        check(len(mine) >= 1, f"alice has an Authentik session to end ({len(mine)} found)")
        for sess in mine:
            authentik_api(env, "DELETE", f"core/authenticated_sessions/{sess['uuid']}/")
        ended = False
        for _ in range(20):  # the call to the app is a background task in Authentik's worker
            time.sleep(1)
            if alice.call(f"{app}/api/v1/me")[0] == 401:
                ended = True
                break
        check(ended, "alice: her app session ends when her Authentik session is ended (back-channel logout from the real IdP)")
    except AssertionError as e:
        check(False, f"alice: back-channel logout check failed: {e}")

    bob = sessions.get("bob")
    if bob:
        status, body = None, None
        status, _, body = bob.call(f"{app}/api/v1/me")
        me = json.loads(body)
        # Logout: needs the CSRF token and an Origin, then ends the session and returns Authentik's end-session URL.
        status, _, _ = bob.call(f"{app}/auth/logout", data=b"", method="POST", headers={"Origin": app})
        check(status == 403, "bob: logout without the CSRF token is refused")
        status, _, body = bob.call(f"{app}/auth/logout", data=b"", method="POST", headers={"Origin": app, "X-CSRF-Token": me["csrf_token"]})
        end = json.loads(body).get("end_session_url", "") if status == 200 else ""
        check(status == 200 and end.startswith(f"{AUTHENTIK}/application/o/franking/end-session/") and "id_token_hint=" in end,
              "bob: logout succeeds and returns Authentik's end-session URL with an id_token_hint")
        status, _, _ = bob.call(f"{app}/api/v1/me")
        check(status == 401, "bob: the session is gone after logout")


def check_seed(env: dict[str, str]) -> None:
    import email.utils
    import re
    from datetime import datetime, timezone

    print("Seeded mailboxes")
    ctx = ssl.create_default_context(cafile=os.path.join(HERE, "certs", "tls.crt"))
    expected = {"alice": 10000, "bob": 300, "carol": 0}
    for user, want in expected.items():
        m = imaplib.IMAP4_SSL("localhost", 1993, ssl_context=ctx)
        m.login(f"{user}@franking.test", env[f"DEV_IMAP_{user.upper()}"])
        total, per = 0, {}
        typ, boxes = m.list()
        for line in boxes:
            name = re.search(rb'"/" (?:"(.*)"|(\S+))$', line)
            mb = (name.group(1) or name.group(2)).decode()
            typ, data = m.status(f'"{mb}"', "(MESSAGES)")
            n = int(re.search(rb"MESSAGES (\d+)", data[0]).group(1))
            per[mb] = n
            total += n
        check(total == want, f"{user}: holds {want} messages (found {total})")
        if want == 0:
            m.logout()
            continue
        check(len([f for f, n in per.items() if n > 0]) >= 5, f"{user}: messages are spread over at least 5 folders {per}")

        m.select("INBOX", readonly=True)
        typ, data = m.sort("(REVERSE ARRIVAL)", "UTF-8", "ALL")
        uids = data[0].split()
        typ, d = m.fetch(uids[0], "(INTERNALDATE)")
        newest = imaplib.Internaldate2tuple(d[0])
        typ, d = m.fetch(uids[-1], "(INTERNALDATE)")
        oldest = imaplib.Internaldate2tuple(d[0])
        check(newest[0] >= 2026, f"{user}: newest INBOX message is dated {newest[0]}-{newest[1]:02d}, not delivery time")
        check(oldest[0] <= 2013, f"{user}: oldest INBOX message is dated {oldest[0]}-{oldest[1]:02d}")
        if user == "alice":
            years = set()
            for u in uids[:: max(1, len(uids) // 200)]:
                typ, d = m.fetch(u, "(INTERNALDATE)")
                years.add(imaplib.Internaldate2tuple(d[0])[0])
            check(len(years) >= 12, f"{user}: INTERNALDATE spans {len(years)} different years")
            typ, data = m.search(None, "UNSEEN")
            unseen = len(data[0].split())
            check(0 < unseen < len(uids) // 6, f"{user}: INBOX has {unseen} unseen of {len(uids)}")
            typ, data = m.search(None, "SUBJECT", '"Hostile HTML"')
            check(len(data[0].split()) == 2, f"{user}: the 2 hostile-HTML test messages are in INBOX (found {len(data[0].split())})")
        m.logout()


def main() -> int:
    env = load_env()
    check_oidc(env)
    check_dovecot(env)
    if "--app" in sys.argv:
        check_app(env, sys.argv[sys.argv.index("--app") + 1].rstrip("/"))
    if "--seeded" in sys.argv:
        check_seed(env)
    print()
    if failures:
        print(f"{len(failures)} check(s) failed")
        return 1
    print("dev stack OK")
    return 0


if __name__ == "__main__":
    sys.exit(main())
