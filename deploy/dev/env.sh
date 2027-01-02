# Source this from the repository root (`. deploy/dev/env.sh`). It points the app at the dev stack: the
# database, Authentik as the identity provider, and the master key file. Run deploy/dev/setup.sh first.
set -a
. deploy/dev/.env
set +a
export FRK_DATABASE_URL="${FRK_DATABASE_URL:-postgres://postgres:pw@localhost:55432/frk?sslmode=disable}"
export FRK_OIDC_ISSUER_URL="http://localhost:9000/application/o/franking/" # "localhost", not 127.0.0.1: see 31, DEV-4
export FRK_OIDC_CLIENT_ID="franking-dev"
export FRK_OIDC_CLIENT_SECRET="$FRANKING_OIDC_CLIENT_SECRET"
export FRK_MASTER_KEY_FILE="deploy/dev/master.key"
export FRK_LOG_FORMAT="${FRK_LOG_FORMAT:-text}"
# Users reach the app through the Vite dev server, which proxies /api and /auth to :8080. Authentik has both
# http://localhost:5173/auth/callback and http://localhost:8080/auth/callback registered.
export FRK_BASE_URL="${FRK_BASE_URL:-http://localhost:5173}"
# The end-to-end tests sign in dozens of times a minute from one address. Production keeps the strict defaults.
export FRK_AUTH_RATE_LIMIT_RPS="${FRK_AUTH_RATE_LIMIT_RPS:-5}"
export FRK_AUTH_RATE_LIMIT_BURST="${FRK_AUTH_RATE_LIMIT_BURST:-100}"
# Dovecot, as the app reaches it. Dev Dovecot is self-signed, so its certificate is trusted explicitly.
export FRK_IMAP_ADDR="${FRK_IMAP_ADDR:-localhost:1993}"
export FRK_IMAP_CA_FILE="${FRK_IMAP_CA_FILE:-deploy/dev/certs/tls.crt}"
# The MCP endpoint and the access tokens of Settings → Connections (docs/spec/10) are on in the dev stack.
export FRK_MCP_ENABLED="${FRK_MCP_ENABLED:-true}"
