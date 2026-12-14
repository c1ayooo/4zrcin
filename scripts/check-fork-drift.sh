#!/usr/bin/env sh
# Thin entry: the kernel drift check against the upstream kernel.
#
# All comparison logic lives in cmd/zrcin-gate (-check-fork-drift), the same
# single implementation the gate runs as a step and scripts/check-fork-drift.ps1
# calls; this script only locates the repository root and forwards arguments.
#
#   ./scripts/check-fork-drift.sh
#   ./scripts/check-fork-drift.sh -upstream-dir ../saker
#   ./scripts/check-fork-drift.sh -list      # registry lines for the current tree
#
# Every file taken from the upstream kernel must equal the identity-renamed
# upstream or be a hook registered in fork/kernel-hooks.txt. The upstream checkout
# is resolved like the gate: -upstream-dir, $KERNEL_UPSTREAM_DIR,
# .build/upstream-src, then the sibling ../saker. Without one the check records
# a skip and exits 0 — the build never needs the upstream.
#
# Run `./scripts/gate.sh -h` for the shared options.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

command -v go >/dev/null 2>&1 || {
  echo "找不到 go：需要 Go 1.26+（Debian/Ubuntu: sudo apt-get install -y golang-go，或按 https://go.dev/dl/ 安装官方 tarball 并把 bin 加入 PATH）。" >&2
  exit 1
}

cd "$root"
exec go run ./cmd/zrcin-gate -check-fork-drift "$@"
