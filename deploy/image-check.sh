#!/bin/sh
# Proves the properties the container image is meant to have, by running it the way production does:
#   - runs as a non-root user, with a read-only root filesystem, no capabilities and no new privileges;
#   - holds the one binary and nothing of the repository (no secrets, no sources, no dev files);
#   - starts from mounted secret files, migrates, serves the web app and the API, and its HEALTHCHECK goes green;
#   - writes nothing to its filesystem, and never prints a secret;
#   - stops cleanly on SIGTERM;
#   - refuses to start without a master key, or with one anyone can write.
# It uses the dev Postgres (task db:up) and a throwaway database, and changes nothing else. Image: $IMAGE (franking:dev).
set -eu
cd "$(dirname "$0")/.."
umask 077

IMAGE=${IMAGE:-franking:dev}
NAME=frk-image-check
PORT=18081
NET=frk-dev_default
DB=frk_image_check
work=$(mktemp -d)
fail() { echo "IMAGE CHECK FAILED: $*" >&2; exit 1; }
ok() { echo "   ok: $*"; }
psql_() { docker compose -f deploy/dev/compose.yaml exec -T postgres psql -U postgres -v ON_ERROR_STOP=1 -At "$@"; }
cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker rm -f "$NAME-ls" >/dev/null 2>&1 || true
  psql_ -d postgres -c "drop database if exists $DB with (force)" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT INT TERM

docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "$IMAGE does not exist: run \`task image\` first."

echo "== 1. what the image is"
user=$(docker image inspect "$IMAGE" --format '{{.Config.User}}')
[ "$user" = "65532:65532" ] || fail "the image runs as '$user', not as the non-root user 65532."
ok "runs as $user"
docker image inspect "$IMAGE" --format '{{.Config.Healthcheck.Test}}' | grep -q "healthcheck" || fail "the image has no HEALTHCHECK."
ok "has a HEALTHCHECK"
echo "   size: $(docker image inspect "$IMAGE" --format '{{.Size}}' | awk '{printf "%.1f MB", $1/1048576}')"

echo "== 2. what is inside"
docker create --name "$NAME-ls" "$IMAGE" >/dev/null
docker export "$NAME-ls" | tar -t > "$work/files.txt"
docker rm "$NAME-ls" >/dev/null
[ -f "$work/files.txt" ] || fail "could not list the image."
if grep -E '(^|/)(master\.key|\.env|passwd\.dev|tls\.key|id_rsa)$|\.pem$|\.go$|\.sql$|node_modules|(^|/)(web|deploy|docs|internal|cmd)/' "$work/files.txt" | grep -vE '^usr/(share|lib)/|^etc/ssl/' ; then
  fail "the image contains files that do not belong in it (listed above)."
fi
ok "no secrets, sources or dev files in the image ($(wc -l < "$work/files.txt" | tr -d ' ') entries, one of them /frk)"

echo "== 3. the binary under the production restrictions"
secure="--read-only --cap-drop ALL --security-opt no-new-privileges --pids-limit 256 --memory 256m"
# shellcheck disable=SC2086
out=$(docker run --rm $secure "$IMAGE" version) || fail "'frk version' did not run under the restrictions."
label=$(docker image inspect "$IMAGE" --format '{{index .Config.Labels "org.opencontainers.image.version"}}')
case "$out" in "$label"*) ok "frk version: $out (the same as the image's version label)";; *) fail "the binary says '$out' but the image says '$label'.";; esac

echo "== 4. it refuses to start without a good master key"
# shellcheck disable=SC2086
if docker run --rm $secure -e FRK_DATABASE_URL=postgres://x@y/z "$IMAGE" serve >"$work/nokey.txt" 2>&1; then fail "started without a master key."; fi
grep -q "FRK_MASTER_KEY_FILE" "$work/nokey.txt" || fail "no helpful message without a key: $(cat "$work/nokey.txt")"
ok "no key: refuses, and says why"
"$PWD/bin/frk" keys generate > "$work/open.key" 2>/dev/null || go run ./cmd/frk keys generate > "$work/open.key" 2>/dev/null
chmod 666 "$work/open.key"
# shellcheck disable=SC2086
if docker run --rm $secure -v "$work/open.key:/run/secrets/master.key:ro" -e FRK_MASTER_KEY_FILE=/run/secrets/master.key -e FRK_DATABASE_URL=postgres://x@y/z "$IMAGE" serve >"$work/open.txt" 2>&1; then fail "started with a world-writable master key."; fi
grep -q "world-writable" "$work/open.txt" || fail "no helpful message for a world-writable key: $(cat "$work/open.txt")"
ok "a master key anyone can write: refuses"

echo "== 5. it serves, from mounted secrets, on a read-only filesystem"
psql_ -d postgres -c "drop database if exists $DB with (force)" >/dev/null
psql_ -d postgres -c "create database $DB" >/dev/null
go run ./cmd/frk keys generate > "$work/master.key" 2>/dev/null
chmod 644 "$work/master.key" # what a mounted Kubernetes Secret looks like to the container user
printf 'postgres://postgres:pw@postgres:5432/%s?sslmode=disable' "$DB" > "$work/database-url"
chmod 644 "$work/database-url"
# shellcheck disable=SC2086
docker run -d --name "$NAME" --network "$NET" $secure -p 127.0.0.1:$PORT:8080 \
  -v "$work/master.key:/run/secrets/master.key:ro" -v "$work/database-url:/run/secrets/database-url:ro" \
  -e FRK_DATABASE_URL_FILE=/run/secrets/database-url -e FRK_MASTER_KEY_FILE=/run/secrets/master.key \
  -e FRK_OIDC_ISSUER_URL=http://localhost:9000/application/o/franking/ -e FRK_OIDC_CLIENT_ID=franking-dev -e FRK_OIDC_CLIENT_SECRET=not-a-real-secret \
  -e FRK_IMAP_ADDR=dovecot:993 -e FRK_BASE_URL=http://localhost:$PORT -e FRK_LOG_LEVEL=debug \
  "$IMAGE" >/dev/null
for _ in $(seq 1 60); do
  s=$(docker inspect "$NAME" --format '{{.State.Health.Status}}' 2>/dev/null || echo none)
  [ "$s" = healthy ] && break
  [ "$(docker inspect "$NAME" --format '{{.State.Running}}')" = true ] || { docker logs "$NAME" 2>&1 | tail -20 >&2; fail "the container exited."; }
  sleep 1
done
[ "$s" = healthy ] || { docker logs "$NAME" 2>&1 | tail -20 >&2; fail "the HEALTHCHECK never went green (status: $s)."; }
ok "the container's own HEALTHCHECK is green"

base=http://127.0.0.1:$PORT
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
[ "$(code $base/readyz)" = 200 ] || fail "/readyz is not 200."
ok "/readyz: the database is reachable and was migrated"
tables=$(psql_ -d "$DB" -c "select count(*) from information_schema.tables where table_name in ('users','user_secrets','sessions','audit_log','user_databases','river_job')")
[ "$tables" = 6 ] || fail "migrations did not create the tables ($tables of 6)."
ok "migrations ran inside the read-only container"

curl -s -D "$work/page.h" -o "$work/page.html" "$base/connect"
grep -q 'id="app"' "$work/page.html" || fail "the web app is not served at /connect."
grep -qi "^content-security-policy: .*script-src 'self'" "$work/page.h" || fail "the page has no content security policy."
grep -qi "^x-frame-options: DENY" "$work/page.h" || fail "the page can be framed."
ok "the web app is served with its policy"
js=$(grep -o '/assets/index-[A-Za-z0-9_-]*\.js' "$work/page.html" | head -1)
[ -n "$js" ] || fail "no script is referenced by the page."
curl -s -D "$work/js.h" -o /dev/null -H 'Accept-Encoding: gzip' "$base$js"
grep -qi "^content-encoding: gzip" "$work/js.h" && grep -qi "immutable" "$work/js.h" && grep -qi "^content-type: text/javascript" "$work/js.h" || fail "the script is not served compressed, cached and typed: $(cat "$work/js.h")"
ok "assets: gzip, immutable cache, correct type"
font=$(grep -o '/assets/[A-Za-z0-9_.-]*\.woff2' "$work/page.html" | head -1 || true)
[ "$(code "$base/assets/does-not-exist.js")" = 404 ] || fail "a missing asset did not 404."
[ "$(code "$base/api/v1/meta")" = 200 ] || fail "/api/v1/meta is not 200."
[ "$(code "$base/api/v1/me")" = 401 ] || fail "/api/v1/me without a session is not 401."
[ "$(code "$base/api/v1/nope")" = 404 ] || fail "an unknown API path is not 404."
curl -s "$base/api/v1/nope" | grep -q "problem\|not-found" || fail "an unknown API path is not a JSON problem."
ok "API: meta 200, me 401 without a session, unknown path 404 as JSON"
[ "$(code -X POST "$base/connect")" = 405 ] || fail "POST to the app is not refused."
ok "the app answers only GET and HEAD"

echo "== 6. it writes nothing, and says nothing it should not"
# Docker itself creates the mount points of the two secret files (/run/secrets/...). Nothing else may appear.
changes=$(docker diff "$NAME" | grep -vE '^[ACD] /run(/secrets(/(database-url|master\.key))?)?$' || true)
[ -z "$changes" ] || { echo "$changes" >&2; fail "the container changed its filesystem (listed above)."; }
ok "docker diff: no file was created, changed or deleted (apart from the secret mount points)"
docker logs "$NAME" > "$work/logs.txt" 2>&1
for secret in "$(cat "$work/master.key")" not-a-real-secret "postgres:pw@"; do
  ! grep -qF -- "$secret" "$work/logs.txt" || fail "a secret appears in the logs."
done
ok "no secret in the logs ($(wc -l < "$work/logs.txt" | tr -d ' ') lines at debug level)"
# Look at the running process itself, from a second container that shares its process namespace.
proc=$(docker run --rm --pid "container:$NAME" alpine:3.22 sh -c 'for p in /proc/[0-9]*; do [ "$(cat $p/comm 2>/dev/null)" = frk ] && grep -E "^(Uid|CapEff|NoNewPrivs):" $p/status; done' | tr -s '\t ' ' ')
echo "$proc" | grep -q "^Uid: 65532 65532" || fail "the process is not running as uid 65532: $proc"
ok "the process runs as uid 65532"
echo "$proc" | grep -q "^CapEff: 0000000000000000" || fail "the process has Linux capabilities: $proc"
ok "the process has no Linux capabilities"
echo "$proc" | grep -q "^NoNewPrivs: 1" || fail "the process can gain privileges: $proc"
ok "the process cannot gain privileges"

echo "== 7. it stops cleanly on SIGTERM"
start=$(date +%s)
docker stop -t 30 "$NAME" >/dev/null
took=$(( $(date +%s) - start ))
exit_code=$(docker inspect "$NAME" --format '{{.State.ExitCode}}')
[ "$exit_code" = 0 ] || { docker logs "$NAME" 2>&1 | tail -10 >&2; fail "exit code $exit_code after SIGTERM (a hard kill is 137)."; }
[ "$took" -le 15 ] || fail "took ${took}s to stop."
ok "exit code 0 after ${took}s"

echo
echo "IMAGE CHECK PASSED: non-root, read-only, no capabilities, nothing of the repository inside, serves, migrates, healthy, quiet, stops cleanly."
