# 镜像源可覆盖：默认 docker.io；国内构建时传 --build-arg REGISTRY=docker.m.daocloud.io。
# 不写 # syntax 指令：避免 BuildKit 额外去 Docker Hub 拉 dockerfile frontend。
ARG REGISTRY=docker.io

# 构建阶段。go.mod/go.sum 单独一层：只改代码时不会重新下载依赖。
FROM ${REGISTRY}/library/golang:1.27-alpine AS build
WORKDIR /src

# VERSION 由 compose / CI 注入，最终写进二进制（qclip version）。
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags="-s -w -X github.com/sky/cloud-clipdaboard/internal/version.Version=${VERSION}" \
      -o /out/qclip ./cmd/qclip

# 运行阶段：只要 ca 证书（HTTPS 客户端）与时区，镜像保持最小。
FROM ${REGISTRY}/library/alpine:3.22

ARG VERSION=dev

LABEL org.opencontainers.image.title="QClip" \
      org.opencontainers.image.description="跨设备粘贴板 + MCP 上下文入口" \
      org.opencontainers.image.source="https://github.com/sky/cloud-clipdaboard" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"

RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 -h /data ctx \
 && mkdir -p /data/blobs \
 && chown -R ctx:ctx /data

COPY --from=build /out/qclip /usr/local/bin/qclip

# 数据卷：/data/blobs 存密文对象，/data/kek 存首次启动自动生成的主密钥。
# 用 bind mount 时记得让 UID 10001 可写。
USER ctx
WORKDIR /data
ENV CTX_ADDR=0.0.0.0:8787 \
    CTX_BLOB_DIR=/data/blobs

EXPOSE 8787

# 镜像级健康检查：docker run 与 compose 都能直接用。
# 若自定义了 CTX_ADDR，用 compose 的 healthcheck 覆盖这里。
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=6 \
  CMD wget -qO- http://127.0.0.1:8787/healthz >/dev/null || exit 1

ENTRYPOINT ["qclip"]
CMD ["serve"]
