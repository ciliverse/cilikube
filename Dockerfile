# ---- Stage 1: BUILDER ----
FROM golang:1.26-alpine AS builder

# gcc / musl / sqlite headers: gorm sqlite uses mattn/go-sqlite3, which needs cgo.
RUN apk add --no-cache git ca-certificates tzdata gcc musl-dev sqlite-dev

# Override with --build-arg GOPROXY=... for a private module mirror.
ARG GOPROXY=https://proxy.golang.org,direct
ENV CGO_ENABLED=1
ENV GOOS=linux

# 设置工作目录
WORKDIR /build

# 复制 go.mod 和 go.sum 文件
COPY go.mod go.sum ./

# 下载依赖
RUN --mount=type=cache,target=/go/pkg/mod \
    (go mod download || go mod download || go mod download) && go mod verify

# 复制源代码
COPY . .

# 获取构建信息
ARG VERSION
ARG BUILD_TIME
ARG GIT_COMMIT

# 编译应用
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" && go build -trimpath -tags 'netgo,osusergo,sqlite_omit_load_extension' \
    -ldflags="-linkmode external -extldflags -static -w -s -X github.com/ciliverse/cilikube.BuildVersion=${VERSION} -X github.com/ciliverse/cilikube.BuildTime=${BUILD_TIME} -X github.com/ciliverse/cilikube.GitCommit=${GIT_COMMIT:-unknown}" \
    -o cilikube \
    ./cmd/server


# ---- Stage 2: RUNNER ----
FROM alpine:3.24 AS runner

# The same static executable is included in the portable Linux bundles.
RUN apk add --no-cache ca-certificates tzdata helm kubectl && \
    update-ca-certificates

# 创建非 root 用户
RUN addgroup -g 1001 -S appgroup && \
    adduser -u 1001 -S appuser -G appgroup

# 设置工作目录
WORKDIR /app

# 从构建阶段复制二进制文件和配置
COPY --from=builder /build/cilikube ./
COPY --from=builder /build/configs/config.container.yaml ./configs/config.yaml
COPY --from=builder /build/plugins/hello/index.html /build/plugins/hello/plugin.json ./plugins/hello/
COPY --from=builder /build/plugins/runbook/index.html /build/plugins/runbook/plugin.json ./plugins/runbook/
# Casbin model (loaded as ./pkg/auth/model.conf from process cwd /app)
COPY --from=builder /build/pkg/auth/model.conf ./pkg/auth/model.conf

# 设置文件权限
RUN mkdir -p /app/data /app/uploads /app/kube && \
    chown -R appuser:appgroup /app && \
    chown -R root:root /app/plugins && \
    chmod -R a-w /app/plugins && \
    chmod +x /app/cilikube

# 健康检查
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/ready || exit 1

# 暴露端口
EXPOSE 8080

# 切换到非 root 用户
USER appuser

# 设置入口点
ENTRYPOINT ["./cilikube"]
