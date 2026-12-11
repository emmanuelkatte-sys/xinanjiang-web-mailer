# 多阶段构建：静态编译，运行镜像只含两个二进制
FROM golang:1.26-alpine AS build

WORKDIR /src

# 先拉依赖，利用层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/xjweb ./cmd/web \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/xjengine ./cmd/engine

FROM alpine:3.20

RUN adduser -D -u 10001 -h /data app
COPY --from=build /out/xjweb /usr/local/bin/xjweb
COPY --from=build /out/xjengine /usr/local/bin/xjengine

USER app
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["xjweb", "-addr", "0.0.0.0:8080", "-data", "/data"]
