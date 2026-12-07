#!/bin/sh
# The restore drill (14 §4): can the data be brought back from a backup, and is the backup plus the master key enough
# to read it? Takes a dump of the dev database, restores it into a fresh database, then proves:
#   1. the restored data matches the original (row counts, schema version);
#   2. every stored data key and mailbox password opens with the master key (`frk keys verify`);
#   3. the app starts on the restored copy and reports ready, without running a single migration;
#   4. a DIFFERENT master key cannot open anything (the negative control: the check can fail, and the key is part of
#      the backup that must be kept).
#   5/6. the rotation: a new master key re-wraps every data key, and the old key is no longer needed.
# The production version of this drill restores a CloudNativePG backup (P9). The steps to prove are the same.
set -eu
cd "$(dirname "$0")/../.."
umask 077

. deploy/dev/env.sh
compose="docker compose -f deploy/dev/compose.yaml"
src=frk
dst=frk_restore_drill
port=18080
work=$(mktemp -d)
pid=""

psql_() { $compose exec -T postgres psql -U postgres -v ON_ERROR_STOP=1 -At "$@"; }
fail() { echo "DRILL FAILED: $*" >&2; exit 1; }
cleanup() {
  [ -n "$pid" ] && { kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; }
  psql_ -d postgres -c "drop database if exists $dst with (force)" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT INT TERM

go build -o "$work/frk" ./cmd/frk
frk="$work/frk"
url_for() { echo "postgres://postgres:pw@localhost:55432/$1?sslmode=disable"; }

# The dev database is brought to the current schema first, as `task dev` would. The restored copy is not: it must
# already be current, since it is started with migrations off (step 4).
FRK_DATABASE_URL=$(url_for $src) "$frk" migrate >/dev/null

echo "== 1. the original: what is in the database, and does it open with the key?"
FRK_DATABASE_URL=$(url_for $src) "$frk" keys verify | sed 's/^/   /'
passwords=$(FRK_DATABASE_URL=$(url_for $src) "$frk" keys verify | sed -n 's/.*, \([0-9]*\) stored mailbox passwords.*/\1/p')
[ "${passwords:-0}" -ge 1 ] || fail "the database has no stored mailbox password, so this drill would prove nothing. Run \`task e2e:stack\` (it leaves alice and bob connected) and try again."

counts() { # counts of what matters, one line, from database $1
  psql_ -d "$1" -c "select (select count(*) from users) || ' users, ' || (select count(*) from user_secrets) || ' secrets, ' || (select count(*) from user_databases) || ' user databases, ' || (select count(*) from audit_log) || ' audit rows, schema ' || (select max(version_id) from goose_db_version)"
}
before=$(counts $src)
echo "   original: $before"

echo "== 2. back up, and restore into a fresh database"
$compose exec -T postgres pg_dump -U postgres -Fc "$src" > "$work/backup.dump"
echo "   backup: $(wc -c < "$work/backup.dump" | tr -d ' ') bytes"
psql_ -d postgres -c "drop database if exists $dst with (force)" >/dev/null
psql_ -d postgres -c "create database $dst" >/dev/null
$compose exec -T postgres pg_restore -U postgres -d "$dst" --no-owner --exit-on-error < "$work/backup.dump"
after=$(counts $dst)
echo "   restored: $after"
[ "$before" = "$after" ] || fail "the restored data differs from the original (is the dev app running and writing? stop it and retry)."

echo "== 3. the restored copy opens with the master key"
FRK_DATABASE_URL=$(url_for $dst) "$frk" keys verify | sed 's/^/   /'

echo "== 4. the app starts on the restored copy and is ready (no migrations run)"
FRK_DATABASE_URL=$(url_for $dst) FRK_AUTO_MIGRATE=false FRK_HTTP_ADDR=127.0.0.1:$port FRK_BASE_URL=http://localhost:$port FRK_LOG_LEVEL=warn \
  "$frk" serve >"$work/app.log" 2>&1 &
pid=$!
ready=""
for _ in $(seq 1 60); do
  if curl -sf "http://127.0.0.1:$port/readyz" >/dev/null 2>&1; then ready=yes; break; fi
  kill -0 "$pid" 2>/dev/null || { tail -20 "$work/app.log" >&2; fail "the app exited on the restored database."; }
  sleep 0.5
done
[ -n "$ready" ] || { tail -20 "$work/app.log" >&2; fail "the app never became ready on the restored database."; }
echo "   /readyz ok on the restored database"
kill "$pid"; wait "$pid" 2>/dev/null || true; pid=""

echo "== 5. negative control: a different master key must open nothing"
"$frk" keys generate > "$work/wrong.key" 2>/dev/null
if FRK_DATABASE_URL=$(url_for $dst) FRK_MASTER_KEY_FILE="$work/wrong.key" "$frk" keys verify >"$work/neg.txt" 2>&1; then
  fail "the wrong master key opened the restored data: the check proves nothing."
fi
echo "   refused as it should: $(grep -c 'does not have' "$work/neg.txt") users cannot be read without the right key"

echo "== 6. key rotation drill, on the restored copy of the real data"
"$frk" keys generate > "$work/new.key" 2>/dev/null
old_key_file="$FRK_MASTER_KEY_FILE"
rot() { FRK_DATABASE_URL=$(url_for $dst) FRK_MASTER_KEY_FILE="$work/new.key" FRK_MASTER_KEY_PREVIOUS_FILES="$old_key_file" "$frk" keys "$@"; }
rot status | sed 's/^/   /'
rot rotate | sed 's/^/   /'
rot status | grep -q "can be emptied" || fail "after the rotation something is still under the old key."
FRK_DATABASE_URL=$(url_for $dst) FRK_MASTER_KEY_FILE="$work/new.key" "$frk" keys verify | sed 's/^/   (new key alone) /'
if FRK_DATABASE_URL=$(url_for $dst) "$frk" keys verify >/dev/null 2>&1; then
  fail "the OLD master key still opens the rotated data: nothing was really rotated."
fi
echo "   the old key no longer opens the data, the new one opens all of it, mailbox passwords included"

echo
echo "DRILLS PASSED: backup restored, data identical, secrets open with the key, app ready, wrong key refused, key rotated."
