FROM easytier/easytier:latest AS easytier-bin

FROM oven/bun:1-slim AS bun-bin

FROM node:24-bookworm AS agent-clis
ENV NPM_CONFIG_PREFIX=/opt/alma-agents
RUN mkdir -p /opt/alma-agents \
 && npm install -g --no-audit --no-fund \
    @openai/codex \
    @agentclientprotocol/codex-acp \
    @anthropic-ai/claude-code \
    acp-extension-claude \
    @earendil-works/pi-coding-agent \
    pi-acp \
 && ln -sf acp-extension-claude /opt/alma-agents/bin/claude-code-acp

FROM golang:1.26-bookworm AS go-builder
ARG PIX_SERVER_VERSION=0.4.3192
WORKDIR /src

COPY server-go/go.mod server-go/go.sum ./
COPY server-go/third_party ./third_party
RUN go mod download

COPY server-go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.buildVersion=${PIX_SERVER_VERSION}" -o /out/alma-server ./cmd/alma-server

FROM node:22-bookworm AS node-builder
WORKDIR /app
RUN corepack enable

COPY package.json pnpm-lock.yaml .npmrc tsconfig.json ./
RUN pnpm install --frozen-lockfile --ignore-scripts

COPY scripts ./scripts
COPY shared ./shared
COPY electron ./electron
RUN pnpm exec tsx scripts/build-server.ts

FROM ghcr.io/yetone/alma-server:latest
ARG PIX_SERVER_VERSION=0.4.3192
USER root
RUN apt-get update \
 && apt-get install -y --no-install-recommends bubblewrap xvfb x11vnc fluxbox chromium novnc fonts-wqy-zenhei \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /home/alma/browser-profile \
 && chown -R 1001:1001 /home/alma/browser-profile
COPY --from=go-builder --chown=1001:1001 /out/alma-server /opt/alma-server/go/alma-server
COPY --from=node-builder --chown=1001:1001 /app/bin/server.mjs /opt/alma-server/lib/server.mjs
COPY --from=easytier-bin --chown=1001:1001 /usr/local/bin/easytier-core /opt/alma-server/resources/easytier/easytier-core
COPY --from=easytier-bin --chown=1001:1001 /usr/local/bin/easytier-cli /opt/alma-server/resources/easytier/easytier-cli
COPY --from=bun-bin --chown=1001:1001 /usr/local/bin/bun /usr/local/bin/bun
COPY --from=agent-clis --chown=1001:1001 /opt/alma-agents /opt/alma-agents
RUN chmod +x /opt/alma-server/go/alma-server /opt/alma-server/lib/server.mjs /opt/alma-server/resources/easytier/easytier-core /opt/alma-server/resources/easytier/easytier-cli /usr/local/bin/bun \
 && ln -sf /opt/alma-server/runtime/node /usr/local/bin/node \
 && printf '%s\n' "${PIX_SERVER_VERSION}" > /opt/alma-server/VERSION
ENV PATH="/opt/alma-agents/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
USER alma
