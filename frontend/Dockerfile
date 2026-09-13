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
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml tsconfig.base.json ./
COPY apps/web/package.json apps/web/
COPY apps/mobile/package.json apps/mobile/
COPY packages/api/package.json packages/api/
COPY packages/tokens/package.json packages/tokens/
COPY packages/i18n/package.json packages/i18n/
RUN pnpm install --frozen-lockfile

# Copy sources and build only the web app.
COPY . .
ENV NEXT_TELEMETRY_DISABLED=1
# Baked into the browser bundle at BUILD time: browsers reach the gateway via
# the host-mapped port (:8080), not the compose-internal hostname.
ARG NEXT_PUBLIC_GATEWAY_URL=http://localhost:8080
ENV NEXT_PUBLIC_GATEWAY_URL=$NEXT_PUBLIC_GATEWAY_URL
# Map style JSON endpoint, baked into the browser bundle at BUILD time.
# Default: the self-hosted Martin tiles container (docker/maps.yml, host
# port :3005, docs/plans/maps-selfhost.md). Override to point prod at a
# proxied /tiles path or to fall back to the public OpenFreeMap CDN:
#   --build-arg NEXT_PUBLIC_MAP_STYLE_URL=https://tiles.openfreemap.org/styles/bright
ARG NEXT_PUBLIC_MAP_STYLE_URL=http://localhost:3005/style/bright
ENV NEXT_PUBLIC_MAP_STYLE_URL=$NEXT_PUBLIC_MAP_STYLE_URL
# Third-party sign-in. These are public client ids (a browser must have them),
# baked in at BUILD time like the two above; the matching secrets live only in
# the auth service. Empty = the button renders disabled and says why, which is
# the honest state of a checkout without provider credentials.
ARG NEXT_PUBLIC_GOOGLE_CLIENT_ID=
ENV NEXT_PUBLIC_GOOGLE_CLIENT_ID=$NEXT_PUBLIC_GOOGLE_CLIENT_ID
ARG NEXT_PUBLIC_FACEBOOK_APP_ID=
ENV NEXT_PUBLIC_FACEBOOK_APP_ID=$NEXT_PUBLIC_FACEBOOK_APP_ID
RUN pnpm --filter @emptio/web build

# Deploy a self-contained copy of the web app: production dependencies only,
# workspace packages resolved, no Expo app and no devDependencies shipped.
RUN pnpm --filter @emptio/web deploy /out/web --prod

# ---------- run: serve the production build on :3000 ----------
FROM node:20-alpine AS runner
WORKDIR /app
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3000 \
    # Server components fetch the gateway inside the compose network; compose
    # sets GATEWAY_URL=http://api-gateway:8080 (overridable).
    GATEWAY_URL=http://api-gateway:8080
COPY --from=build /out/web /app
EXPOSE 3000
# Invoke the installed binary directly — pnpm/corepack are build-time tools.
CMD ["node_modules/.bin/next", "start"]
