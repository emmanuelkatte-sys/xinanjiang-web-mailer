# 新安江 Web 发件平台 — 常用任务
# Windows 下若无 make，直接执行对应 go 命令即可。

BIN    := bin
GO     ?= go
# 版本：优先取 git 描述，便于 CI 与手工构建口径一致
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build test vet fmt lint run engine clean docker release ci clean-dist

all: build

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN)/xjweb ./cmd/web
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN)/xjengine ./cmd/engine

# 本机调试用（带符号、不裁剪）
build-debug:
	$(GO) build -trimpath -o $(BIN)/xjweb-debug ./cmd/web

test:
	$(GO) test ./... -count=1 -timeout 10m

vet:
	$(GO) vet ./...

fmt:
	gofmt -w ./cmd ./internal

# 与 CI 相同的检查
ci: vet test
	@echo "ci ok"

run: build
	./$(BIN)/xjweb -addr 127.0.0.1:8080 -data data

engine: build
	./$(BIN)/xjengine -selftest

# Linux 发行包（amd64 + arm64，含校验和）
release:
	VERSION=$(VERSION) ./scripts/build-linux.sh

clean-dist:
	rm -rf dist

clean:
	rm -rf $(BIN) dist

docker:
	docker compose up -d --build
