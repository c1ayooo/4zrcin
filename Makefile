# 4zrcin · 常用命令（Windows 上可用 git-bash / WSL / make，或直接用 scripts/ 里的脚本）
#
#   make gate      本地 gate：与 scripts/gate.ps1 / scripts/gate.sh 同一套检查
#                  （Go 构建/静态检查/测试、前端 typecheck/test/build、嵌入产物新鲜度、
#                  文档链接、harness 构建、控制面二进制、构建清单）
#   make manifest  只生成构建清单 -> .build/build-manifest.json（不做检查/构建）
#   make harness   从仓库外的 harness checkout 构建执行器 -> bin/cyber-harness + bin/cyber-scan + bin/cyber-audit
#                  （源码不在本仓库：HARNESS_DIR，默认 .build/harness-src）
#   make repair    构建离线游标修复工具 -> bin/zrcin-repair（用法见 README「离线修复交接游标」）
#   make fork-drift  内核漂移检查：内核文件只带 fork/kernel-hooks.txt 登记过的改动（FORK.md）
#                    需要上游内核检出；没有时记 skip
#   make web       构建控制台前端 -> internal/web/static（产物入库，跑控制面的人不需要 Node）
#   make kb-fetch  从 templates@master 全量拉取世界知识到构建暂存 internal/kb/assets/entries（默认只预览）
#                  暂存的 JSON 不入库；用 KB_REPO/KB_REF/KB_TOKEN/KB_PROXY 指定源，KB_COMMIT=1 才写入；
#                  写入后需重新 go build 才会打进二进制（运行期热更新用控制台的 /api/kb/source）。
#   make run       从源码启动控制台（需先 make harness）
#   make test      跑全部测试
#   make race      数据竞争检测（需 cgo/C 工具链；Windows 本机无 gcc 时用 WSL/CI）
#   make fmt       格式化

BIN     ?= bin
GATE_ARGS ?=
TARGET_OS := $(shell go env GOOS)
EXE     := $(if $(filter windows,$(TARGET_OS)),.exe,)
TAGS    := forceposix emptytemplates noembed osusergo full sqlite $(if $(filter windows,$(TARGET_OS)),,netgo)

# 本仓库不内置 harness 源码；把它单独 checkout 到这里或任意目录，再用
# `make harness HARNESS_DIR=<路径>` 指过来。
HARNESS_DIR ?= .build/harness-src

KB_REPO ?= c1ayooo/templates
KB_REF  ?= master
KB_TOKEN ?=
KB_PROXY ?=
KB_COMMIT ?=

.PHONY: gate manifest harness repair fork-drift web kb-fetch run test race fmt clean

# 本地 gate 的单一实现在 cmd/zrcin-gate；这里只是又一层薄入口（脚本是另外两个）。
gate:
	go run ./cmd/zrcin-gate $(GATE_ARGS)

manifest:
	go run ./cmd/zrcin-gate -manifest-only $(GATE_ARGS)

harness:
	@test -f "$(HARNESS_DIR)/go.mod" || { \
	  echo "找不到 $(HARNESS_DIR)/go.mod：本仓库不内置 harness 源码。" >&2; \
	  echo "先单独 clone c1ayooo/cyber-harness 的 master，再用 HARNESS_DIR 指过去，例如：" >&2; \
	  echo "  git clone --branch master https://github.com/c1ayooo/cyber-harness.git .build/harness-src" >&2; \
	  echo "  make harness HARNESS_DIR=.build/harness-src" >&2; \
	  exit 1; \
	}
	cd "$(HARNESS_DIR)" && go build -tags "$(TAGS)" -o "$(CURDIR)/$(BIN)/cyber-harness$(EXE)" ./cmd/cyber-harness
	cd "$(HARNESS_DIR)" && go build -tags "$(filter-out full,$(TAGS))" -o "$(CURDIR)/$(BIN)/cyber-scan$(EXE)" ./cmd/cyber-scan
	@# cyber-audit 与上游发布版同构（arsenal_embed）：三个审计工具打进二进制，
	@# 运行期不再联网下载。工具包首次生成时从 GitHub 发布页下载（约 31 MB），之后
	@# 缓存在 harness 检出的 cmd/audit/internal/toolchain/assets（不入库）；首次
	@# 需要外网时按本机代理惯例带上 https_proxy/http_proxy。配方与 harness 仓
	@# Makefile 的 audit 目标同配方。
	cd "$(HARNESS_DIR)" && GOOS=$$(go env GOOS) GOARCH=$$(go env GOARCH) go run github.com/chainreactors/crtm/cmd/crtm-bundle -config cmd/audit/bundle.yaml -target "$$(go env GOOS)/$$(go env GOARCH)" -output cmd/audit/internal/toolchain -package toolchain
	cd "$(HARNESS_DIR)" && CGO_ENABLED=0 GOWORK=off go -C cmd/audit build -trimpath -buildvcs=false -ldflags "-s -w" -tags "arsenal_embed" -o "$(CURDIR)/$(BIN)/cyber-audit$(EXE)" .
	@echo "ok: $(BIN)/cyber-harness$(EXE) + cyber-scan$(EXE) + cyber-audit$(EXE)"

# 离线游标修复工具：停掉 zrcin 且项目暂停后，对单个意图显式预览/提交消费游标。
repair:
	go build -o "$(BIN)/zrcin-repair$(EXE)" ./cmd/zrcin-repair
	@echo "ok: $(BIN)/zrcin-repair$(EXE)"

fork-drift:
	go run ./cmd/zrcin-gate -check-fork-drift

# 前端产物是 go:embed 的来源，所以它入库；只有改界面时才需要 Node。
web:
	pnpm install
	pnpm build
	@echo "ok: internal/web/static"

kb-fetch:
	@args="-repo $(KB_REPO) -ref $(KB_REF)"; \
	if [ -n "$(KB_TOKEN)" ]; then args="$$args -token $(KB_TOKEN)"; fi; \
	if [ -n "$(KB_PROXY)" ]; then args="$$args -proxy $(KB_PROXY)"; fi; \
	if [ -n "$(KB_COMMIT)" ]; then args="$$args -commit"; fi; \
	go run ./cmd/zrcin-kb-fetch $$args

run:
	go run ./cmd/zrcin --addr 127.0.0.1:8080 --data ./data --harness ./$(BIN)/cyber-harness$(EXE) --scan ./$(BIN)/cyber-scan$(EXE)

test:
	# Scope matches cmd/zrcin-gate: ./data lives inside the module and a real
	# engagement drops target source there, which makes ./... fail.
	go test ./cmd/... ./internal/...

# 数据竞争检测：-race 需要 cgo/C 工具链（Linux gcc / Windows MinGW-w64 gcc）。
# 缺编译器时给出可读指引，而不是一个难懂的 cgo 错误。
RACE_PKGS ?= ./internal/api ./internal/lifecycle ./internal/verifier ./internal/store ./internal/decider ./internal/board ./internal/collab

race:
	@command -v "$$(go env CC)" >/dev/null 2>&1 || { \
	  echo "race 检测需要 C 工具链（cgo）：本机没有 $$(go env CC)。" >&2; \
	  echo "请用 WSL/Docker/Linux 跑 make race，或安装 MinGW-w64（见 CONTRIBUTING）" >&2; \
	  exit 1; \
	}
	CGO_ENABLED=1 go test -race -count=1 -timeout 30m $(RACE_PKGS)

fmt:
	gofmt -w cmd internal

clean:
	rm -rf $(BIN)
