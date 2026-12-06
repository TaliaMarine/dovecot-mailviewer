#!/bin/sh
# Starts the app against the dev stack, signs people in through the real Authentik, then stops the app.
# The group re-check is set to 2 s so the refresh and removal-from-group checks do not take 15 minutes.
set -eu
cd "$(dirname "$0")/../.."

. deploy/dev/env.sh
export FRK_BASE_URL=http://localhost:8080 FRK_HTTP_ADDR=:8080 FRK_GROUPS_RECHECK=2s FRK_LOG_LEVEL=info

if curl -s -o /dev/null http://localhost:8080/healthz; then
  echo "something already listens on :8080. Stop it first (it would be checked instead of this build)." >&2
  exit 1
fi

go build -o /tmp/frk-check ./cmd/frk
/tmp/frk-check serve >/tmp/frk-check.log 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true; wait $pid 2>/dev/null || true' EXIT INT TERM

for _ in $(seq 1 60); do
  curl -sf http://localhost:8080/healthz >/dev/null 2>&1 && break
  kill -0 $pid 2>/dev/null || { echo "the app exited:" >&2; tail -20 /tmp/frk-check.log >&2; exit 1; }
  sleep 0.5
done

python3 -I deploy/dev/check.py --app http://localhost:8080 || { echo "--- app log (tail) ---" >&2; tail -25 /tmp/frk-check.log >&2; exit 1; }
