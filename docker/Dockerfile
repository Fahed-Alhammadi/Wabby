# Wabby: one image with the engine (the public side) and the console (web interface and API).
# They run as two separate processes, started and kept running by `wabby` (cmd/wabby).
FROM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
# pnpm in the version package.json names ("packageManager"). Installed with npm, because newer
# Node images no longer include corepack.
RUN npm install -g "$(node -p "require('./package.json').packageManager")" && pnpm install --frozen-lockfile
COPY web ./
# vite.config.ts writes the build to ../internal/manager/webui/dist
RUN pnpm build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web /src/internal/manager/webui/dist ./internal/manager/webui/dist
ARG VERSION=0.2.8
ARG BUILD=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/fahed-alhammadi/wabby/internal/version.Version=${VERSION} -X github.com/fahed-alhammadi/wabby/internal/version.Build=${BUILD}" \
      -o /out/ ./cmd/wabby ./cmd/wabby-engine ./cmd/wabby-console ./cmd/wabby-cli

FROM alpine:3.25
# git is used by "Git deploy"; nothing else in Wabby starts other programs.
RUN apk add --no-cache ca-certificates tzdata setpriv git
COPY --from=build /out/ /usr/local/libexec/
COPY docker/entrypoint.sh /usr/local/bin/wabby-entrypoint
# Each command goes through the entrypoint, so it always runs as PUID:PGID (see entrypoint.sh).
RUN for name in wabby wabby-engine wabby-console wabby-cli; do \
      printf '#!/bin/sh\nexec /usr/local/bin/wabby-entrypoint /usr/local/libexec/%s "$@"\n' "$name" > "/usr/local/bin/$name" && \
      chmod 0755 "/usr/local/bin/$name" || exit 1; \
    done
# Internal defaults. Nothing here needs changing in docker-compose.yaml.
ENV HOME=/tmp \
    WABBY_OWN_DIRS="/data /sites /run/wabby" \
    WABBY_HTTP_ADDR=:80,:8080 \
    WABBY_HTTPS_ADDR=:443,:8443 \
    WABBY_PUBLIC_HTTPS_PORT=443 \
    WABBY_CONSOLE_ADDR=:8090 \
    GIT_TERMINAL_PROMPT=0 \
    GIT_CONFIG_NOSYSTEM=1
VOLUME ["/data", "/sites"]
# 8080 and 8443 are the ports of releases before 0.2.7; compose files written for them keep working.
EXPOSE 80 443 443/udp 8080 8443 8443/udp 8090
HEALTHCHECK --interval=15s --timeout=10s --start-period=15s --retries=3 CMD ["wabby", "healthcheck"]
ENTRYPOINT ["wabby-entrypoint"]
CMD ["wabby"]
