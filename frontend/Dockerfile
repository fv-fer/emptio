# emptio web client (Next.js App Router) — pnpm workspace monorepo.
# The workspace also contains the Expo mobile app, but only @emptio/web is
# built/served here; mobile stays a local dev tool (Expo dev server).
#
# Build context is frontend/, so paths below are relative to it.
# syntax=docker/dockerfile:1

# ---------- build: install workspace deps + production Next.js build ----------
FROM node:20-alpine AS build
WORKDIR /app

# pnpm itself is pinned by "packageManager" in package.json (corepack reads it).
RUN corepack enable

# Copy manifests first so dependency install layers stay cacheable. Every
# workspace package.json must exist before install or pnpm cannot resolve the
# workspace:* links referenced by apps/web.
COPY package.json pnpm-workspace.yaml tsconfig.base.json ./
COPY apps/web/package.json apps/web/
COPY apps/mobile/package.json apps/mobile/
COPY packages/api/package.json packages/api/
COPY packages/tokens/package.json packages/tokens/
COPY packages/i18n/package.json packages/i18n/
RUN pnpm install --no-frozen-lockfile

# Copy sources and build only the web app.
COPY . .
ENV NEXT_TELEMETRY_DISABLED=1
# Baked into the browser bundle at BUILD time: browsers reach the gateway via
# the host-mapped port (:8080), not the compose-internal hostname.
ARG NEXT_PUBLIC_GATEWAY_URL=http://localhost:8080
ENV NEXT_PUBLIC_GATEWAY_URL=$NEXT_PUBLIC_GATEWAY_URL
RUN pnpm --filter @emptio/web build

# ---------- run: serve the production build on :3000 ----------
FROM node:20-alpine AS runner
WORKDIR /app/apps/web
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3000 \
    # Server components fetch the gateway inside the compose network; compose
    # sets GATEWAY_URL=http://api-gateway:8080 (overridable).
    GATEWAY_URL=http://api-gateway:8080
COPY --from=build /app /app
EXPOSE 3000
# Invoke the installed binary directly — pnpm/corepack are build-time tools.
CMD ["node_modules/.bin/next", "start"]
