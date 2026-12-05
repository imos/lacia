# syntax=docker/dockerfile:1
# The images of the Kubernetes template (deploy/kubernetes), for linux/amd64
# and linux/arm64. Two targets:
#
#   runtime  lacia serve and the conversations (Codex, Claude Code)
#   browser  Chromium on an Xpra screen, shown on the web page "ブラウザー"
#
# Public tools only. No lacia binary, settings, records or credentials: the
# Pod fetches lacia from a release on its first start (run.sh), and keeps it
# and every login on its volumes. Built by .github/workflows/image.yml.
# Claude Code needs Node.js 22 or later; Debian has 20.
FROM node:24.11.0-trixie-slim AS node
FROM debian:trixie-slim AS base
ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl tini tzdata \
    && rm -rf /var/lib/apt/lists/*

FROM base AS runtime
ARG CODEX_VERSION=0.174.0
ARG CLAUDE_CODE_VERSION=2.1.336
ARG PLAYWRIGHT_CLI_VERSION=0.1.25
COPY --from=node /usr/local/ /usr/local/
RUN apt-get update && apt-get install -y --no-install-recommends \
    git openssh-client gh python3 python3-venv procps less unzip xz-utils \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global @openai/codex@${CODEX_VERSION} \
       @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} \
       @playwright/cli@${PLAYWRIGHT_CLI_VERSION} \
    && rm -rf /root/.npm
# Files of a volume can belong to another uid than the one running Git,
# notably on a directory of the Mac shared by Docker Desktop.
RUN git config --system --add safe.directory '*' \
    && useradd --uid 1000 --user-group --home-dir /state/home --no-create-home lacia
USER 1000:1000
ENTRYPOINT ["/usr/bin/tini", "--"]

FROM base AS browser
# Xpra comes from its own repository: the HTML5 client is not in Debian.
# Change the date to take new packages past the cache of a layer.
ARG REFRESH=2026-12-04
RUN echo "Packages as of ${REFRESH}" \
    && curl -fsSLo /usr/share/keyrings/xpra.asc https://xpra.org/xpra.asc \
    && curl -fsSLo /etc/apt/sources.list.d/xpra.sources https://raw.githubusercontent.com/Xpra-org/xpra/master/packaging/repos/trixie/xpra.sources \
    && apt-get update && apt-get install -y --no-install-recommends \
       chromium fonts-noto-cjk xpra-server xpra-x11 xpra-html5 xvfb xauth dbus-x11 \
    && rm -rf /var/lib/apt/lists/*
USER 65534:65534
ENTRYPOINT ["/usr/bin/tini", "--"]
