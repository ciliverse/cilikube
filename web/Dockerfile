# ---- Build React UI ----
FROM node:24-alpine AS builder
RUN npm install --global pnpm@10.33.0
WORKDIR /build
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

# ---- Serve static assets ----
FROM nginx:1.30-alpine AS runner
COPY --from=builder /build/dist /usr/share/nginx/html
ENV CILIKUBE_BACKEND=127.0.0.1:8080
COPY nginx.conf /etc/nginx/templates/default.conf.template
EXPOSE 80
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1/ || exit 1
