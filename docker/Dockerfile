# Wabby: one image with the engine (the public side) and the console (web interface and API).
# They run as two separate processes, started and kept running by `wabby` (cmd/wabby).
#
# The web interface and the programs are built on the build machine's own platform
# ($BUILDPLATFORM) and only the final stage is per platform: the web files are the same
# everywhere, and Go builds for another processor directly (CGO is off; SQLite is pure Go).
# Building them under emulation took most of a release's 20 minutes.
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
# pnpm in the version package.json names ("packageManager"). Installed with npm, because newer
# Node images no longer include corepack.
RUN npm install -g "$(node -p "require('./package.json').packageManager")" && pnpm install --frozen-lockfile
COPY web ./
# vite.config.ts writes the build to ../internal/manager/webui/dist
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY legal.go LICENSE NOTICE CHANGELOG.md ./
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web /src/internal/manager/webui/dist ./internal/manager/webui/dist
ARG VERSION=1.2.0
ARG BUILD=dev
# Set by BuildKit to the platform being built (linux/amd64 or linux/arm64).
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/fahed-alhammadi/wabby/internal/version.Version=${VERSION} -X github.com/fahed-alhammadi/wabby/internal/version.Build=${BUILD}" \
      -o /out/ ./cmd/wabby ./cmd/wabby-engine ./cmd/wabby-console ./cmd/wabby-cli

# The country database that comes with the image: DB-IP "IP to Country Lite" (CC BY 4.0), one
# release a month. GEOIP_MONTH (YYYY-MM) picks the release and keeps the build cache honest;
# without it the current month is used, and last month while this month's file is not out yet.
# The smoke test opens the file in a running container and checks its type.
FROM --platform=$BUILDPLATFORM alpine:3.25 AS geoip
ARG GEOIP_MONTH=""
RUN set -eu; apk add --no-cache curl >/dev/null; \
    now="$(date -u +%s)"; \
    for month in "${GEOIP_MONTH:-$(date -u +%Y-%m)}" "$(date -u -d "@$((now - 28 * 86400))" +%Y-%m)"; do \
      if curl -fsSL --retry 3 -o /tmp/country.mmdb.gz "https://download.db-ip.com/free/dbip-country-lite-${month}.mmdb.gz"; then \
        echo "$month" > /geoip-release; break; \
      fi; \
    done; \
    test -s /geoip-release || { echo "could not download the DB-IP country database" >&2; exit 1; }; \
    gzip -t /tmp/country.mmdb.gz && gunzip -c /tmp/country.mmdb.gz > /country.mmdb; \
    test "$(wc -c < /country.mmdb)" -gt 1000000; \
    echo "DB-IP IP to Country Lite $(cat /geoip-release), sha256 $(sha256sum /country.mmdb | cut -d' ' -f1)"

FROM alpine:3.25
# git is used by "Git deploy"; nothing else in Wabby starts other programs.
RUN apk add --no-cache ca-certificates tzdata setpriv git
COPY --from=build /out/ /usr/local/libexec/
COPY docker/entrypoint.sh /usr/local/bin/wabby-entrypoint
COPY --from=geoip /country.mmdb /geoip-release /usr/local/share/wabby/
# Each command goes through the entrypoint, so it always runs as PUID:PGID (see entrypoint.sh).
RUN for name in wabby wabby-engine wabby-console wabby-cli; do \
      printf '#!/bin/sh\nexec /usr/local/bin/wabby-entrypoint /usr/local/libexec/%s "$@"\n' "$name" > "/usr/local/bin/$name" && \
      chmod 0755 "/usr/local/bin/$name" || exit 1; \
    done
# Internal defaults. Nothing here needs changing in docker-compose.yaml.
ENV HOME=/tmp \
    WABBY_OWN_DIRS="/data /sites /run/wabby" \
    WABBY_HTTP_ADDR=:80 \
    WABBY_HTTPS_ADDR=:443 \
    WABBY_PUBLIC_HTTPS_PORT=443 \
    WABBY_CONSOLE_ADDR=:8090 \
    WABBY_GEOIP_BUILTIN=/usr/local/share/wabby/country.mmdb \
    GIT_TERMINAL_PROMPT=0 \
    GIT_CONFIG_NOSYSTEM=1
VOLUME ["/data", "/sites"]
EXPOSE 80 443 443/udp 8090
HEALTHCHECK --interval=15s --timeout=10s --start-period=15s --retries=3 CMD ["wabby", "healthcheck"]
ENTRYPOINT ["wabby-entrypoint"]
CMD ["wabby"]
