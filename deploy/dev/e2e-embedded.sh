#!/bin/sh
# Runs the real-stack browser tests against bin/frk, the binary with the web app built in, on :8080. This is what the
# container image runs, so the page policy, the static files and the compression are the production ones.
set -eu
cd "$(dirname "$0")/../.."

. deploy/dev/env.sh
export FRK_BASE_URL=http://localhost:8080 FRK_HTTP_ADDR=:8080 FRK_LOG_LEVEL=warn

if curl -s -o /dev/null http://localhost:8080/healthz; then
  echo "something already listens on :8080. Stop it first (it would be tested instead of bin/frk)." >&2
  exit 1
fi

bin/frk serve >/tmp/frk-embedded.log 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true; wait $pid 2>/dev/null || true' EXIT INT TERM

for _ in $(seq 1 60); do
  curl -sf http://localhost:8080/healthz >/dev/null 2>&1 && break
  kill -0 $pid 2>/dev/null || { echo "bin/frk exited:" >&2; tail -20 /tmp/frk-embedded.log >&2; exit 1; }
  sleep 0.5
done

FRK_E2E_ORIGIN=http://localhost:8080 pnpm --dir web e2e:stack || { echo "--- app log (tail) ---" >&2; tail -25 /tmp/frk-embedded.log >&2; exit 1; }
