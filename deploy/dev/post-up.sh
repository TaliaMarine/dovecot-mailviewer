#!/bin/sh
# Re-applies the Franking blueprint to Authentik after the stack is up, so edits to
# deploy/dev/authentik/blueprints take effect without recreating containers. Idempotent.
set -eu
cd "$(dirname "$0")"
. ./.env

api() { curl -sf -H "Authorization: Bearer $AUTHENTIK_BOOTSTRAP_TOKEN" "$@"; }

# Authentik reports healthy before its worker has registered the blueprint on a first start.
for _ in $(seq 1 90); do
  id=$(api "http://localhost:9000/api/v3/managed/blueprints/?search=Franking" 2>/dev/null |
    python3 -c "import sys,json; r=json.load(sys.stdin)['results']; print(r[0]['pk'] if r else '')" 2>/dev/null || true)
  [ -n "$id" ] && break
  sleep 2
done
[ -n "${id:-}" ] || { echo "post-up: the Franking blueprint never appeared in Authentik" >&2; exit 1; }
api -X POST "http://localhost:9000/api/v3/managed/blueprints/$id/apply/" -o /dev/null
echo "post-up: blueprint applied"
