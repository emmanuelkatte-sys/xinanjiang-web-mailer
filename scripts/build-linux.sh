#!/usr/bin/env bash
# 交叉编译 Linux 发行包（amd64 / arm64），含版本注入、校验和与打包。
#
# 用法：
#   ./scripts/build-linux.sh                 # 版本取 git describe
#   VERSION=1.2.3 ./scripts/build-linux.sh   # 指定版本
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
OUT="dist"
LDFLAGS="-s -w -X main.version=${VERSION}"

echo "==> 版本 ${VERSION} (${COMMIT})"
rm -rf "$OUT"
mkdir -p "$OUT"

for target in linux/amd64 linux/arm64; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  pkg="xjmail-${VERSION}-${GOOS}-${GOARCH}"
  dir="${OUT}/${pkg}"
  mkdir -p "$dir"

  echo "==> 编译 ${GOOS}/${GOARCH}"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath -buildvcs=false \
    -ldflags "${LDFLAGS}" -o "${dir}/xjweb" ./cmd/web
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath -buildvcs=false \
    -ldflags "${LDFLAGS}" -o "${dir}/xjengine" ./cmd/engine

  # 随包附带部署样例，避免运维去仓库翻
  cp deploy/systemd/xjweb.service "$dir/"
  cp deploy/xjweb.env.example "$dir/"
  cp deploy/nginx.conf.example "$dir/"
  cp docs/DEPLOY-LINUX.md "$dir/README.md" 2>/dev/null || true

  cat > "$dir/BUILD-INFO" <<EOF
version: ${VERSION}
commit: ${COMMIT}
built_at: ${BUILT_AT}
go: $(go version)
target: ${GOOS}/${GOARCH}
EOF

  # 校验和（部署后可用 sha256sum -c 验证传输完整性）
  ( cd "$dir" && sha256sum xjweb xjengine > SHA256SUMS )
  tar -C "$OUT" -czf "${OUT}/${pkg}.tar.gz" "$pkg"
  echo "    打包 ${OUT}/${pkg}.tar.gz"
done

# 顶层校验和，便于一次性验证
( cd "$OUT" && sha256sum ./*.tar.gz > SHA256SUMS )
echo "==> 完成"
ls -lh "$OUT"/*.tar.gz
