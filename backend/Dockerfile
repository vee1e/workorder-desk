# syntax=docker/dockerfile:1
# =============================================================================
# Work Order Management — backend image
#
# Build context: MONOREPO ROOT (npm workspaces resolve from root lockfile).
# Targets: dev | prod (default)
# =============================================================================

FROM alpine:3.21 AS base
RUN apk add --no-cache nodejs npm
WORKDIR /app

COPY package.json package-lock.json tsconfig.base.json eslint.config.js prettier.config.js ./
COPY packages/shared/package.json ./packages/shared/package.json
COPY backend/package.json ./backend/package.json
COPY frontend/package.json ./frontend/package.json

RUN --mount=type=cache,target=/root/.npm \
    MONGOMS_DISABLE_POSTINSTALL=1 npm ci --no-audit --no-fund --workspace=@workorders/shared --workspace=@workorders/backend --include-workspace-root=false

# -----------------------------------------------------------------------------
# Stage 2: build — compile shared + backend, then install backend-only prod deps.
# -----------------------------------------------------------------------------
FROM base AS build

COPY packages/shared/ ./packages/shared/
RUN npm run build -w @workorders/shared

COPY backend/ ./backend/
RUN npm run build -w backend

# Install ONLY backend + shared production dependencies (excludes frontend deps
# such as react/react-dom/react-router and all devDependencies).
RUN --mount=type=cache,target=/root/.npm \
    rm -rf node_modules \
    && npm ci --omit=dev --no-audit --no-fund --workspace=@workorders/shared --workspace=@workorders/backend --include-workspace-root=false \
    && find node_modules -type f \( -name "*.d.ts" -o -name "*.map" -o -name "*.md" \) -delete

# -----------------------------------------------------------------------------
# Stage 3: prod (DEFAULT) — minimal runtime image (nodejs only, no npm/yarn).
# -----------------------------------------------------------------------------
FROM alpine:3.21 AS prod
RUN apk add --no-cache nodejs ca-certificates \
    && addgroup -g 1000 node \
    && adduser -u 1000 -G node -s /bin/sh -D node

ENV NODE_ENV=production
WORKDIR /app

COPY --chown=node:node --from=build /app/package.json ./package.json
COPY --chown=node:node --from=build /app/node_modules ./node_modules
COPY --chown=node:node --from=build /app/packages/shared/package.json ./packages/shared/package.json
COPY --chown=node:node --from=build /app/packages/shared/dist ./packages/shared/dist
COPY --chown=node:node --from=build /app/backend/package.json ./backend/package.json
COPY --chown=node:node --from=build /app/backend/dist ./backend/dist

WORKDIR /app/backend
EXPOSE 4000
USER node

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD node -e "fetch('http://127.0.0.1:4000/health').then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))"

CMD ["node", "dist/server.js"]

# -----------------------------------------------------------------------------
# Stage 4: dev — full deps + source, tsx watch hot reload.
# -----------------------------------------------------------------------------
FROM base AS dev

ENV NODE_ENV=development
WORKDIR /app

COPY packages/shared/ ./packages/shared/
RUN npm run build -w @workorders/shared

COPY backend/ ./backend/
WORKDIR /app/backend

EXPOSE 4000
CMD ["npx", "tsx", "watch", "src/server.ts"]
