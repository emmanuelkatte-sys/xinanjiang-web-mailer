# 新安江 Web 发件平台 — 常用任务
# Windows 下若无 make，直接执行对应 go 命令即可。

BIN := bin
GO ?= go

.PHONY: all build test vet run engine clean docker

all: build

build:
	$(GO) build -trimpath -o $(BIN)/xjweb ./cmd/web
	$(GO) build -trimpath -o $(BIN)/xjengine ./cmd/engine

test:
	$(GO) test ./... -count=1

vet:
	$(GO) vet ./...

run: build
	./$(BIN)/xjweb -addr 127.0.0.1:8080 -data data

engine: build
	./$(BIN)/xjengine -selftest

clean:
	rm -rf $(BIN)

docker:
	docker compose up -d --build
