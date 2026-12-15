# 贡献指南

欢迎提交问题、文档修正与代码贡献。参与前请阅读[安全策略](SECURITY.md)、[架构文档](docs/01-architecture.md)与[协作约定](AGENTS.md)。

## 授权与内容来源

只提交虚构目标、假凭据和脱敏材料。不要提交客户信息、真实目标、证据、API key、登录令牌或本地配置。第三方内容需说明来源并保留许可证。贡献本项目即表示你有权提交这些内容，并同意按 [AGPL-3.0](LICENSE) 发布；第三方资产遵循其原有许可，见 [NOTICE](NOTICE)。

## 开发环境与检查

Windows 与 Linux 是同等支持的开发与验收平台：两平台都需要 Go 1.26+、Node.js 24+、pnpm 与 Git。真实实例的验收记录目前只有 Windows；Linux 上构建与测试可跑，端到端实例行为尚未做过验收。Windows 执行宿主还需要 Git for Windows 的 Bash 与 POSIX 工具。

安装前端依赖（每个平台各自执行一次 `pnpm install`，原生依赖按平台安装）。控制台组件库在主仓 `web/packages` 里，没有子模块要初始化：

```bash
pnpm install
```

### 构建前提

控制面编译时链接引擎与八个伴生模块，它们都不在本仓库。`go.mod` 的 `replace` 指向与本仓库同级的本地检出，缺任何一个，`go build`、`go vet`、`go test` 都无法解析依赖：

| 同级目录 | 内容 |
| --- | --- |
| `../cyber-harness` | 引擎 fork：Hub、scan 与 `cyber-audit` 的源码；构成见它的 `FORK.md` |
| `../4zops` | 远程操作模块 |
| `../4zwebshell` | 受管 webshell 模块 |
| `../4znotify` | IM 通知与报告发布模块（渠道适配、投递引擎、飞书知识库发布） |
| `../4zcontrol` | 模型网关失败分类（`llmfail`）、运行窗口判定（`runwindow`）与 WAF 识别判定及出站减速的载荷约定和节点扩展（`wafpolicy`、`extension/wafslowdown`） |
| `../4zfence` | 围栏类型与判定（范围规则表 `scoperules`、实例红线 `globalfence`，控制台一侧使用） |
| `../4zreport` | 报告伴生模块（引用核验 `evidencecheck`、CVSS 4.0 算分 `cvss`、复现包 `replay`、修复后复测 `retest`、报告评测 `eval`） |
| `../4zassets` | 资产库模块（实体模型、镜像存储、查询语言与覆盖度） |
| `../4zherald` | 发布信标模块（版本检测与比较、产物选择、SHA-256 校验） |

引擎模块一律解析到 `c1ayooo/*` 名下的镜像（`go.mod` 的 replace）；replace 不会穿过模块 replace 传递，所以每个编译引擎代码的模块（4zops、4zwebshell、4zcontrol）带同一份 replace 块。

另一条独立命令是 `cmd/zrcin-report-eval`（报告评测，见 docs/report-eval.md）：改报告体例前后对固定合成样本跑一次真实生成并比较，不属于本地 gate 的一部分——它调用实例配置的模型，只在显式给出实例地址与操作员会话 JWT 的环境变量时运行，且要求目标实例以 `--report-eval` 启动（临时数据目录的隔离实例；真实实例上两条评测路由是 404）。

### 内核与本仓的分界（FORK.md 纪律）

控制面由两部分组成：改名后原样保留的内核文件（来自 `kksty/saker`）与本仓的产品文件。内核文件只带登记过的 hook：每一处改动带 `4z` 注释，并在 `fork/kernel-hooks.txt` 里按内容摘要登记（规则见根目录 `FORK.md`）；`scripts/check-fork-drift.sh` 逐文件比对内核文件与改名后的上游，gate 的第 8 步就是它，提交前跑一遍。给 harness 加能力或动两仓之间的契约前，先读 `../cyber-harness/` 的 `FORK.md` 与 `AGENTS.md`：上游文件只带登记过的 hook、协议只加不改、4z 行为只在产品根组合。

### 本地 gate

提交前在仓库根目录运行本地 gate，与 CI 完全同一条命令。检查只有一份实现（`cmd/zrcin-gate`），`scripts/gate.ps1` 与 `scripts/gate.sh` 只负责定位仓库根并透传参数和退出码，`make gate` 等价。两平台的检查项相同。

Windows / PowerShell：

```powershell
pwsh -File scripts/gate.ps1
```

Linux / macOS：

```bash
./scripts/gate.sh      # 或 bash scripts/gate.sh
```

gate 串行执行并逐步打印耗时，在第一个失败的步骤停下：

1. `go build ./cmd/... ./internal/...`
2. `go vet ./cmd/... ./internal/...`
3. `go test ./cmd/... ./internal/... -count=1`（默认 `-timeout 20m`；Windows 脚本入口默认再加 `-p 1` 串行）
4. 前端 `pnpm --dir web typecheck`、`test`、`build`，并比较嵌入产物
5. `node scripts/check-docs.mjs`
6. vendored 代码漂移检查（AOP 生成代码 + IOA 协议源，见下[协议](#协议)）
7. 从 harness 检出构建 `cyber-harness`、`cyber-scan` 与 `cyber-audit`（cyber-audit 的工具包首次生成会从 GitHub 下载约 31 MB，之后读检出内的缓存；需要外网时代理走标准 `https_proxy`）
8. 构建 `bin/zrcin` 与 `bin/zrcin-repair`
9. 写构建清单 `.build/build-manifest.json`（字段说明见 [README](README.md#104-构建清单)）

Go 命令不用 `./...`：默认数据目录 `./data` 在模块内，一次真实测试会把目标源码落到 `data/projects/<id>/cases/…`，Go 会把它们当包，`./...` 于是在跑过项目的机器上必红。仓库自己的包都在 `cmd/` 与 `internal/` 下，搬到别处时 `cmd/zrcin-gate` 的覆盖率测试会失败。

缺依赖时 gate 明确失败并给出两平台安装指引，不静默跳过。需要部分检查时用显式开关（`-skip-web`、`-skip-harness`、`-manifest-only`、`-no-model-probe`），全部开关见 `go run ./cmd/zrcin-gate -h`。

gate 默认对 active provider 发一次 `max_tokens=1` 的模型请求以记录真实 model id。模型配置来自 `--harness-config` / `ZRCIN_HARNESS_CONFIG` / `~/.cyber/cyber.yaml`；无配置或探测失败只记录原因，不使 gate 失败。清单只记录是否设置了 API key，不写入 key 本身；它记录本机路径，不提交。

前端测试包含纯函数和真实 React 组件的状态回归，不需要运行控制面或调用模型。前端测试直接执行 `.ts`，需要 Node 运行时启用 TypeScript 支持：`node -p "process.config.variables.node_use_amaro"` 应为 `true`，否则改用官方 Node 二进制包。`internal/web/static` 是入库的嵌入产物，前端源码修改后必须重新构建并一并提交；gate 在构建前后比较该目录，只有本次重建新产生的差异才算失败（工作树原本就脏不算失败）。资源不足时可用 `go test -p 1 ./cmd/... ./internal/...`。在 WSL 中直接跑 Windows 上的 checkout 时先执行 `git config --global core.autocrlf true`（与 Git for Windows 默认一致），否则 git 会把整棵树当作已修改。

### 持续集成与发布

`.github/workflows/ci.yml` 在 `master` 的推送与每个 PR 上跑同一份 gate：先按上面的布局检出控制面与伴生模块（`work/4zrcin` 与 `work/<仓名>`，清单在 `.github/actions/checkout-siblings`），装 Go、Node 与 pnpm，然后 `./scripts/gate.sh -no-model-probe`。CI 不增删检查项，本地 gate 通过就等于 CI 通过；要加检查改 `cmd/zrcin-gate`，不在 workflow 里另写一套。伴生模块的改动没合进各自默认分支时 CI 编不过（`cyber-harness`、`4znotify` 是 `master`，其余是 `main`）；私有仓需要给 `SIBLING_TOKEN`。

`.github/workflows/release.yml` 由 `v*` 标签触发，交叉编译 `linux`/`darwin` 的 `amd64`/`arm64` 与 `windows/amd64`（`CGO_ENABLED=0`），产物名形如 `zrcin_<tag>_<os>_<arch>[.exe]`，附一份合并的 `SHA256SUMS`。发布二进制必须用 `-ldflags "-X main.buildVersion=<tag> -X main.buildCommit=<sha>"` 把版本号打进去，否则运行时报 `dev`，版本面板永远不报更新。同一发布只放一个同类二进制：产物选择取第一个名称同时含 OS 与 arch 的资产，多放一个会让它选错。

### 世界知识内置条目

条目数据在 `c1ayooo/templates` 的 `master` 分支（`entries/<id>.json`），本仓不保存这些 JSON。`internal/kb/assets/entries` 只是构建暂存，`*.json` 被 `.gitignore` 忽略；需要内置层时先拉取，再构建：

```bash
make kb-fetch
make kb-fetch KB_COMMIT=1
```

预览会打印提交、条目数与将被删除的过期 JSON，不改文件；`KB_COMMIT=1` 才写入，并删除远端已不存在的 `.json`，保留 `README.md`。运行期热更新不写这里，走控制台的 `/api/kb/source`，写入实例数据目录的远端层。手工增改条目在 `templates@master` 完成；两层的归属与接口见[世界知识](docs/kb.md)。

干净检出里没有这些 JSON 时，内核漂移检查（`go run ./cmd/zrcin-gate -check-fork-drift`，本地 gate 的同一步）会失败：`internal/kb/assets/entries/kbNNN.json` 逐条报「上游有、本仓库没有」。先拉取，再跑检查。

拉取走 GitHub 接口。不带令牌时受匿名限速，客户端最多按 `Retry-After` 等 60 秒，再长就报「GitHub 限速」并失败。等得到就过一会儿再拉；等不到就带令牌（`make kb-fetch KB_COMMIT=1 KB_TOKEN=<令牌>`），或者从另一份已经拉过的同级检出把 `internal/kb/assets/entries/*.json` 拷过来应急。

### 数据竞争检测

并发敏感改动（调度/唤醒、store 事务、decider）还应在有 C 工具链的环境跑 race 检测，它需要 `CGO_ENABLED=1` 与 gcc。`make race`、`scripts/race.sh` 与 `scripts/race.ps1` 跑的是同一组包：

```bash
make race
```

```powershell
powershell -ExecutionPolicy Bypass -File scripts/race.ps1
```

Windows 上没有 gcc 时，可先用 winget 安装 MinGW-w64（`winget install BrechtSanders.WinLibs.POSIX.UCRT`，装完重开终端；`gcc --version` 应输出版本），或者改用 WSL/Docker。

### harness

harness 是本项目的引擎 fork，同级检出在 `../cyber-harness`（发布在 `c1ayooo/cyber-harness`；上游来源与产品补丁的登记见它的 `FORK.md`）。构建 Hub、scan 与 cyber-audit 使用 `scripts/build-harness.ps1`（`-HarnessDir`）或 `scripts/build-harness.sh`（环境变量 `HARNESS_DIR`），默认读 `.build/harness-src`。gate 与 `zrcin-manifest` 按以下顺序找 harness 源码：`-harness-dir` 参数、环境变量 `HARNESS_DIR`、`.build/harness-src`、同级的 `../cyber-harness`。不要把 harness 源码或二进制复制进本仓库。这个查找顺序只决定从哪里构建 Hub 与 scan 二进制；编译控制面本身仍然需要上面的同级检出。cyber-audit 的构建配方与 harness 仓 Makefile 的 `audit` 目标同配方，本仓两处入口（`make harness`、构建脚本）照它构建；gate 的 harness 步骤只重建 Hub 与 scan；工具包资产缓存在检出的 `cmd/audit/internal/toolchain/assets`（不入库），首次生成需要外网。

节点侧的 4z 适配装配在引擎 fork 上（受管 WebShell 与 `ops` 执行体、GitHub 与远程连接两个模型工具），登记在 `../cyber-harness/FORK.md`；改这些适配要在 fork 检出里做并按它的纪律登记，不在本仓重写。

需要宿主集成测试时，显式设置 `ZRCIN_HARNESS_BIN` 和 `ZRCIN_SCAN_BIN`，分别指向 Hub 与 scan 二进制；未设置时相关测试跳过。设置 `ZRCIN_AUDIT_BIN` 可用 cyber-audit 自己的严格解析器校验为审计生成的运行文档（同跳过规则）。它们不替代 gate 的 harness 重建与清单记录。隔离验证及浏览器脚本见[验收说明](scripts/acceptance/README.md)。

### 协议

AOP 生成代码是 vendored，不在本仓手改：`internal/aop/{pb,pty,traffic,tool,types,operation,guardrail}` 的 `*.pb.go` 是 harness 生成文件的副本，只允许把 import 改写到 `internal/aop` 路径（`core/types` 的四份文件放在 `internal/aop/types`，保持上游 package 名，因为生成代码在同一包内互相引用）。gate 的「vendored 代码漂移检查」步骤逐对比较 vendored 文件与 harness 源：比较前规范化 protoc 版本头、package 行、import 路径、本地注释与换行，再算 SHA-256；不一致时 gate 失败并打印首个差异与修复命令，harness 源缺失时该步骤记录 skip、不使 gate 失败（harness 构建步骤自己的缺失规则不变）。`-skip-harness` 只跳过 harness 二进制构建，只要源存在该检查仍会运行。构建清单的 `aop_proto` 字段记录状态、fingerprint、per-file 摘要与 harness commit；文件映射见 [internal/aop/pb/README.md](internal/aop/pb/README.md)。

IOA v1 应用协议（`internal/ioa/protocol/message.go`）也是 vendored 源码，不在本仓库手改：它是 harness `core/collaboration/message.go` 的副本，只改 package（`collaboration` → `protocol`）与文件头来源说明。同一个 gate 步骤也逐对比较它（`internal/buildinfo` 的 `VendoredSources` 表，与 AOP 共用规范化比较）；升级后用 `go run ./cmd/zrcin-gate -sync-vendored-sources` 重新复制，只跑检查用 `-check-vendored-sources`（`-dry-run` 只列出将写入的差异）。`internal/ioa/v1.go` 只是保留既有导出名的薄适配层，不要在那里加减协议规则；映射与升级流程见 [internal/ioa/protocol/README.md](internal/ioa/protocol/README.md)。

升级 harness 后重新同步（只复制上游生成文件，不改语义；复制后立即运行同一漂移检查）：

Windows / PowerShell：

```powershell
pwsh -File scripts/sync-aop-protos.ps1
pwsh -File scripts/sync-aop-protos.ps1 -aop-dry-run   # 只列出将写入的差异，不写盘
```

Linux / macOS：

```bash
bash scripts/sync-aop-protos.sh
bash scripts/sync-aop-protos.sh -aop-dry-run
```

两个脚本与 gate 共用 `cmd/zrcin-gate` 的同一实现，harness 源解析顺序与 gate 相同（`-harness-dir`、`HARNESS_DIR`、`.build/harness-src`、同父目录 `cyber-harness`）。只跑检查而不写盘：`go run ./cmd/zrcin-gate -check-aop-protos` 与 `go run ./cmd/zrcin-gate -check-vendored-sources`。同步后仍需按正常流程跑 gate 并提交更新后的生成文件。

## 变更要求

- 为行为修复添加覆盖真实失败模式的回归测试；协议、授权与数据模型改动需说明兼容性和失败模式。
- `internal/aop` 下的 `*.pb.go` 是 vendored 生成代码：不要手改，先改 harness fork 再运行同步脚本；任何漂移检查失败都按修复指引重新同步，而不是放宽检查。
- `internal/ioa/protocol` 是 vendored 的 harness 源文件：不要手改，先改 harness 的 `core/collaboration/message.go` 再运行 `-sync-vendored-sources`；`internal/ioa` 的适配层与调用方不保留第二套校验。
- 内核文件只带登记过的 hook：改内核文件前读根目录 `FORK.md`，改完跑 `scripts/check-fork-drift.sh` 并登记改动。
- 系统边界与组件职责见[架构文档](docs/01-architecture.md)，持久化契约与恢复细节见[关键机制详解](docs/02-key-mechanisms.md)；运行页见[统一运行页](docs/04-unified-console.md)，世界知识见[世界知识](docs/kb.md)，规则库见[规则库](docs/rules.md)，通知中心见[通知中心](docs/notify.md)，webshell 与远程操作见 [WebShell 契约](docs/webshell.md)与[远程操作契约](docs/ops.md)。
- 一个 PR 聚焦一个问题，描述触发条件、前后行为与验证结果。
- 不提交 `data/`、`.build/`、`bin/`、`logs/` 或数据快照。发布前用仓库的 `.gitleaks.toml` 扫描待发布内容。
- 不重启正在使用的控制面或宿主，不修改运行中的项目数据。验证使用临时目录与本地假模型。

## 反馈问题

Bug 请附版本或提交号、复现步骤、期望与实际行为及脱敏日志。功能建议请说明场景与边界。4zrcin 自身安全问题通过 [安全策略](SECURITY.md)规定的私密渠道报告，不在公开 issue 中披露利用细节。
