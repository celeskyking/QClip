# syntax=docker/dockerfile:1

FROM golang:1.25-alpine AS build
WORKDIR /src

# 先拷 go.mod 再拷源码，让依赖层可以被缓存。
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ctxd ./cmd/ctxd \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ctx   ./cmd/ctx

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 -h /data ctx \
 && mkdir -p /data/blobs \
 && chown -R ctx:ctx /data

COPY --from=build /out/ctxd /usr/local/bin/ctxd
COPY --from=build /out/ctx  /usr/local/bin/ctx

USER ctx
WORKDIR /data
ENV CTX_ADDR=0.0.0.0:8787 \
    CTX_BLOB_DIR=/data/blobs

EXPOSE 8787
ENTRYPOINT ["ctxd"]
CMD ["serve"]
