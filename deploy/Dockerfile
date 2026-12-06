# syntax=docker/dockerfile:1
#
# One image, one file: the Go server with the web app built into it. Build from the repository root:
#
#   docker build -f deploy/Dockerfile -t franking:dev .
#   docker build -f deploy/Dockerfile --build-arg VERSION=1.2.3 --build-arg COMMIT=$(git rev-parse --short HEAD) -t franking:1.2.3 .
#
# Run it the way production does (read-only root filesystem, no capabilities, secrets as mounted files):
#
#   docker run --read-only --cap-drop ALL --security-opt no-new-privileges \
#     -e FRK_DATABASE_URL_FILE=/run/secrets/database-url -e FRK_MASTER_KEY_FILE=/run/secrets/master.key ... \
#     -v ./master.key:/run/secrets/master.key:ro franking:dev
#
# `task image` builds it and `task image:check` proves those properties (docs/ops/image.md).

# ---- the web app -------------------------------------------------------------------------------------------------
FROM node:26-alpine AS web
# Node no longer ships corepack, so pnpm comes from npm, at the version the lockfile was made with.
RUN npm install --global --no-fund --no-audit pnpm@9.12.0
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
# Type check (and the guard that keeps TypeScript on 6.x), then the production build.
RUN pnpm build

# ---- the server --------------------------------------------------------------------------------------------------
FROM golang:1.27-alpine AS server
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
# The built web app goes where the server embeds it from (internal/webui).
RUN find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
COPY --from=web /src/web/dist/ ./internal/webui/dist/
ARG VERSION=dev
ARG COMMIT=
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" -o /out/frk ./cmd/frk

# ---- the image ---------------------------------------------------------------------------------------------------
# Distroless static: no shell, no package manager, CA certificates and time zones included, a non-root user (65532).
FROM gcr.io/distroless/static-debian13:nonroot
ARG VERSION=dev
ARG COMMIT=
LABEL org.opencontainers.image.title="Franking" \
      org.opencontainers.image.description="Read-only search and analytics for a Dovecot mail archive" \
      org.opencontainers.image.source="https://github.com/TaliaMarine/dovecot-mailviewer" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"
COPY --from=server /out/frk /frk
USER 65532:65532
EXPOSE 8080
# The server writes nothing to disk: logs go to stderr, state to Postgres, secrets are read from mounted files.
ENTRYPOINT ["/frk"]
CMD ["serve"]
HEALTHCHECK --interval=15s --timeout=4s --start-period=20s --retries=3 CMD ["/frk", "healthcheck"]
