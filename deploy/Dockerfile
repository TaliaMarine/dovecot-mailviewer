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
# `task image` builds it and `task image:check` proves those properties (docs/ops/image.md). The last stage is the
# default; `--target worker` builds the variant that also carries the attachment readers (the stages are `distroless` and `worker`).

# ---- the web app -------------------------------------------------------------------------------------------------
FROM node:26-alpine AS web
# Node no longer ships corepack, so pnpm comes from npm, at the version the lockfile was made with.
RUN npm install --global --no-fund --no-audit pnpm@9.12.0
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
# The in-app Help is the Markdown of docs/help, read at build time from beside web/ (web/src/help/pages.ts).
COPY docs/help /src/docs/help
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

# ---- the worker image --------------------------------------------------------------------------------------------
# The same binary with the tools that read attachments: poppler (pdftotext, pdftoppm) and tesseract with the languages of
# the archive. Only the worker role needs them, and they are the parsers that touch whatever a stranger attached, so the
# API and the scheduler stay on the distroless image below. Build it with `--target worker`. Run it read-only with a
# writable /tmp (the readers work in a directory of their own there), as FRK_ROLES=worker.
FROM debian:13-slim AS worker
ARG VERSION=dev
ARG COMMIT=
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata poppler-utils \
      tesseract-ocr tesseract-ocr-eng tesseract-ocr-nld tesseract-ocr-fra tesseract-ocr-deu \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/*
LABEL org.opencontainers.image.title="Franking worker" \
      org.opencontainers.image.description="Franking with the attachment readers (poppler, tesseract) for the worker role" \
      org.opencontainers.image.source="https://github.com/TaliaMarine/dovecot-mailviewer" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"
COPY --from=server /out/frk /frk
USER 65532:65532
ENV FRK_ROLES=worker
ENTRYPOINT ["/frk"]
CMD ["serve"]
HEALTHCHECK --interval=15s --timeout=4s --start-period=20s --retries=3 CMD ["/frk", "healthcheck"]

# ---- the image ---------------------------------------------------------------------------------------------------
# Distroless static: no shell, no package manager, CA certificates and time zones included, a non-root user (65532).
FROM gcr.io/distroless/static-debian13:nonroot AS distroless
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
