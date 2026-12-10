#!/usr/bin/env sh
# Build the rc10 Hub + scan node from the independent tianwu/fixes fork.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
harness="${HARNESS_DIR:-$root/.build/harness-src}"

command -v go >/dev/null 2>&1 || {
  echo "找不到 go：请安装 Go 1.26+ 并确保在 PATH 中。" >&2
  exit 1
}

[ -f "$harness/go.mod" ] || {
  echo "找不到 $harness/go.mod：本仓库不内置 harness/" >&2
  echo "先单独 clone c1ayooo/cyber-harness 的 tianwu/fixes，再用 HARNESS_DIR 指过去：" >&2
  echo "  git clone --branch tianwu/fixes https://github.com/c1ayooo/cyber-harness.git .build/harness-src" >&2
  echo "  HARNESS_DIR=.build/harness-src ./scripts/build-harness.sh" >&2
  exit 1
}

out="${1:-$root/bin/cyber-harness}"
# Relative -Out/-ScanOut are resolved against the repository root, exactly like
# scripts/build-harness.ps1; resolving against the caller's cwd made the two
# entry points disagree when invoked from another directory.
case "$out" in /*) ;; *) out="$root/$out" ;; esac
scan_out="${2:-$(dirname "$out")/cyber-scan}"
case "$scan_out" in /*) ;; *) scan_out="$root/$scan_out" ;; esac
mkdir -p "$(dirname "$out")" "$(dirname "$scan_out")"

cd "$harness"
tags="forceposix emptytemplates noembed osusergo sqlite"
# Cross-compiling for Windows must retain its native system DNS resolver too.
target_os="${GOOS:-$(go env GOOS)}"
if [ "$target_os" != "windows" ]; then tags="$tags netgo"; fi
# An existing GOPROXY wins; the fast mirror is only the fallback. This matches
# the PowerShell script, which also leaves an operator-set GOPROXY alone.
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags full" -o "$out" ./cmd/cyber-harness
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags" -o "$scan_out" ./cmd/cyber-scan
# cyber-audit 与上游发布版同构（arsenal_embed）：三个审计工具打进二进制，运行期
# 不再联网下载。工具包首次生成时从 GitHub 发布页下载（约 31 MB），之后缓存在
# harness 检出的 cmd/audit/internal/toolchain/assets（不入库）；首次需要外网时
# 按本机代理惯例带上 https_proxy/http_proxy。配方与 harness 仓 Makefile 的
# audit 目标逐字一致（4zdesign/19 §7 的转发约定）。
host_os=$(go env GOOS); host_arch=$(go env GOARCH)
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  GOOS="$host_os" GOARCH="$host_arch" \
  go run github.com/chainreactors/crtm/cmd/crtm-bundle -config cmd/audit/bundle.yaml -target "$host_os/$host_arch" -output cmd/audit/internal/toolchain -package toolchain
CGO_ENABLED=0 GOWORK=off go -C cmd/audit build -trimpath -buildvcs=false -ldflags "-s -w" -tags "arsenal_embed" \
  -o "$(dirname "$scan_out")/cyber-audit" .
echo "ok: $out"
"$out" --version
"$scan_out" --version
"$(dirname "$scan_out")/cyber-audit" --version
