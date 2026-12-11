# 多阶段构建：静态编译，运行镜像只含两个二进制
FROM golang:1.26-alpine AS build

ARG VERSION=dev
WORKDIR /src

# 先拉依赖，利用层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/xjweb ./cmd/web \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/xjengine ./cmd/engine

FROM alpine:3.20

# 时区与证书：邮件 Date 头与 TLS 校验都依赖
RUN apk add --no-cache tzdata ca-certificates \
 && adduser -D -u 10001 -h /data app
COPY --from=build /out/xjweb /usr/local/bin/xjweb
COPY --from=build /out/xjengine /usr/local/bin/xjengine

ENV TZ=Asia/Shanghai \
    GOMEMLIMIT=1536MiB

USER app
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

# 就绪探针：含 DB ping，比 /api/health 更严格
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/api/readyz || exit 1

ENTRYPOINT ["xjweb", "-addr", "0.0.0.0:8080", "-data", "/data"]
