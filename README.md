# 4zrcin

4zrcin 是面向**已授权**渗透测试的自主平台。操作员给出授权边界与验收标准，指挥官与执行者两个同级模型在真实目标上规划、执行并留下可复核的记录；控制台负责监督、审批与交付。

平台不预设打法：侦察什么、怎么验证、是否利用，由模型按现场判断。4zrcin 只负责三件事——把现场变得可见、把证据留住、提供停手线。

它按**单实例、单操作员账号、多项目**部署：一个 Go 控制面进程承载 API、调度、账本与控制台，harness 宿主（Hub 与 scan 节点）承载模型会话与工具。控制面构建在 `kksty/saker` 的内核上（改名为本产品，内核文件除改名与登记过的 hook 外原样保留），引擎是 `kksty/cyber-harness` `saker/fixes` 分支加产品节点装配的 fork（见 `../cyber-harness/FORK.md` 与根目录 `FORK.md`）。

> 当前为 0.x 版本，接口与账本格式仍可能变化。升级前备份实例数据，并核对[账本兼容规则](docs/01-architecture.md#9-兼容与验证边界)。

## 目录

- [1. 三个实体与两种角色](#1-三个实体与两种角色)
- [2. 一次渗透测试怎么走](#2-一次渗透测试怎么走)
- [3. 能力边界](#3-能力边界)
- [4. 架构总览](#4-架构总览)
- [5. 仓库结构与同级依赖](#5-仓库结构与同级依赖)
- [6. 构建与启动](#6-构建与启动)
- [7. 控制台](#7-控制台)
- [8. 关键机制](#8-关键机制)
- [9. 实例目录、备份与安全](#9-实例目录备份与安全)
- [10. 开发与检查](#10-开发与检查)
- [11. 维护命令](#11-维护命令)
- [12. 文档索引](#12-文档索引)
- [13. 许可与第三方](#13-许可与第三方)

## 1. 三个实体与两种角色

平台只有三个业务实体，代码、提示词与界面文案都用同一套词：

| 实体 | 含义 |
| --- | --- |
| 意图 | 可独立验收的一项工作；是计划中的下一步，不是逐步指令 |
| 事实 | 有稳定 ID、断言版本与来源引用的记录；可更正，可撤回 |
| 线索 | 需要进一步验证的观察或判断；不是事实，不进项目账本 |

两种角色是**同级决策模型**：

- **指挥官**读取项目三份文档的原文（起点、终点、内置约束）、账本与未决事项，登记可独立验收的意图，并派发、改写或停放它们。
- **执行者**拿到内置约束原文与本轮指派，在真实目标上使用宿主工具执行意图。它可以照做、改造、换路或上报；也可以把值得独立开展的工作直接登记为待派发意图。登记本身不起 run；独立可派（前提已记录且未撤回、不依赖运行中意图的产出、无停止标记）的意图它能自行起跑，其余仍走显式派发。

派发给执行者的意图只说明「这一步要做什么、怎样算完成」，不规定怎么打。完成与否以验收标准为准，平台不校验执行者是否照做。

**约束只来自两处**：项目三份核心文档的原文及其机器可读形式（范围规则表与实例红线），以及操作员开启的审批模型（工具审批、JEV、LLM 裁判）。审批只放行被拦的单次调用，不改写授权边界。

## 2. 一次渗透测试怎么走

1. **建立边界**。新建项目，写下起点（已知信息与范围）、终点（验收标准）与内置约束（授权范围、禁止动作）。范围规则表、出口代理与实例红线在项目设置与实例设置里维护。
2. **规划与派发**。指挥官读取文档与账本，登记意图；显式派发后，执行者在同一事务里认领并创建运行。挂载事实在认领时冻结断言版本。
3. **执行与协作**。执行者在真实目标上运行，提交事实与原始证据；执行者之间、执行者与指挥官之间通过 IOA 直接通信，交接沿用原意图与已归档的进展。看门狗负责存活检查、取消失联运行、账本对账与重启恢复。
4. **监督与人工介入**。操作员在控制台看事件流、处理工具审批与操作员请求、接手登录材料与浏览器会话；必要时暂停项目、停止运行或改写未派发的意图。
5. **复核与交付**。需要独立核验时由操作员发起，记录绑定断言版本但不改变事实；报告页先预检再生成；漏洞首次申报与目标全部达成可自动出稿并推送到通知通道；项目可导出为 `.zrcinproj`。

## 3. 能力边界

**宿主提供**（harness 的 Hub 与 scan，可用集合取决于部署与授权）：

- 资产与攻击面侦察、指纹识别、服务与目录发现；
- 漏洞验证与可利用性验证，PoC 在授权范围内执行；
- 浏览器交互、终端命令、HTTP 流量捕获与观测；
- 源码审计执行器 `cyber-audit`（工具包内置 rg、ast-grep、osv-scanner，运行期不联网下载）。

**平台自身提供**：

| 能力 | 入口 / 形态 |
| --- | --- |
| 意图、事实、证据、回执、目标、持续指令、项目文档修订的账本 | 每项目一份 SQLite；WAL + FULL 同步；同项目提交串行 |
| 证据原件留存、结论记录、报告预检 / 生成 / 下载、复现包、修复后复测、自动报告推送 | 证据页、报告页、漏洞详情；漏洞申报与目标达成两个触发点 |
| 独立核验记录 | 绑定事实断言版本的追加记录，不设事实状态、不拦派发；复核记录带逐条引用核验 |
| 运行窗口 | 项目设置页的运行窗口卡片；窗口外自动暂停并取消对外执行，页头「窗口外」徽标，到启动时间自动恢复 |
| WAF 识别与定点暂停 | 项目设置页的「WAF 识别」卡；保全的 HTTP 观察按策略判定，确认只停命中的意图，等人工卡确认后继续派发，继续的那一轮可按出站最小间隔减速 |
| 范围围栏（控制台侧） | 项目范围规则表 + 实例红线 + 出口代理记录；资产入库前按表复核，事后逐条只读核对 |
| 资产库 | 项目所属实体索引（`<项目>/assets/assets.db`），事实单向镜像；查询语言、单位归属、候选先评估再入队 |
| 规则库 | 指纹、POC、字典、spray、extract、workflow 等种类目录；远端规则源按提交同步；扫描作业直接读库内 POC 目录 |
| 世界知识 | 内置 < 远端 < 本实例三层合并；构建期拉取与运行期同步 |
| 漏洞库 | 实例级镜像，9 个分类标签、批量改标、导出；条目可填 CVSS 4.0 向量 |
| GitHub 情报 | 实例级巡检公开代码、仓库、提交、议题与用户，命中保存为线索；检测规则、令牌池、隔离与审计门 |
| 通知中心 | 钉钉、飞书、企业微信、Telegram、邮件、Webhook；通道级事件选择，自动报告的推送目的地 |
| 工具审批 | 工具审批、JEV 与 LLM 裁判；待审项经 `/api/guardrail/pending` 处理，审批记录可在决策页查看 |
| 模型连接与账号链 | 连接 + Key 链，按故障类别冷却与切换；链上没有可用账号才暂停项目 |
| 节点管理 | 本机与远端 scan 节点接入、项目绑定、节点终端、健康探测；审计走一次性 `cyber-audit` 进程 |
| 扫描作业 | 本机 Hub 执行，可查进度、取消、拉回产物并导入为资产 |
| 受管 webshell 台账与远程操作 | SSH / 数据库连接台账，凭据封存；SSH 终端与文件传输、命令走独立通道 |

平台**不内置固定攻击剧本**，不保证发现特定漏洞，也不把协议测试等同于真实渗透效果。

## 4. 架构总览

```mermaid
flowchart LR
    Operator["操作员"] --> Console["Web 控制台"]
    Console -->|"HTTP API · SSE"| Server["Go 控制面"]
    Server <-->|"意图 / 事实 / 证据 / 运行状态"| Ledger[("项目账本 · SQLite")]
    Server <-->|"原件与会话材料"| Workspace[("项目工作区 · cases / runs")]
    Server <-->|"会话、事件与工具调用"| Host["harness 宿主 · Hub + scan + audit"]
    Server <-->|"消息与投影"| IOA[("IOA")]
    Host <--> Nodes["远端 scan 节点"]
```

| 组件 | 职责 |
| --- | --- |
| Go 控制面 `cmd/zrcin` | 项目、账本、调度、指挥官 / 执行者运行编排、HTTP API、嵌入的控制台、SSE、看门狗 |
| Web 控制台 `web/` | 项目壳（`/p/<id>/`）与实例壳（`/g/`）；只消费 API，不持有业务状态 |
| 项目账本 | 意图、运行、事实断言、证据、回执、笔记、目标、持续指令、外部动作、操作员请求、打法、webshell 台账、范围围栏表与文档修订；消息不在这里 |
| 项目工作区 | 证据原件、案例目录、运行材料、授予执行者的本轮指派与知识副本 |
| harness 宿主 | 模型会话与工具执行；Hub 管理会话，scan 执行扫描，audit 做第三方内容审计 |
| IOA | 消息、收件箱与交接的唯一原文；账本不保存消息副本 |
| 远端节点 | 独立 scan 执行位置；案例目录须与控制面同路径可见 |

控制面默认监听 `127.0.0.1:8080`；本机 Hub 默认 `127.0.0.1:18766`（被占用时换空闲端口）。控制台维持一条项目级 SSE 连接（`/api/ioa/stream`），投影变化时发送最近 500 条消息快照。

组件职责、授权边界与数据流见[核心架构](docs/01-architecture.md)；账本事务、证据核验、通信记录与离线修复见[关键机制详解](docs/02-key-mechanisms.md)。

## 5. 仓库结构与同级依赖

### 5.1 本仓库

| 路径 | 内容 |
| --- | --- |
| `cmd/zrcin` | 控制面入口：项目、账本、调度、决策者、HTTP API、嵌入控制台 |
| `cmd/zrcin-gate` | 本地门禁的唯一实现（构建、静态检查、测试、前端、嵌入产物、文档、harness、二进制、清单） |
| `cmd/zrcin-repair` | 离线修复单个意图的交接游标与未完成入账，默认只预览 |
| `cmd/zrcin-report-eval` | 对隔离实例跑报告质量评测（见[报告评测](docs/report-eval.md)） |
| `cmd/zrcin-kb-fetch` | 从 `templates@master` 拉取世界知识到构建暂存 |
| `cmd/zrcin-manifest` | 只生成构建清单，不跑检查 |
| `cmd/zrcin-metrics` | 计算项目目录的纵向与能力使用指标 |
| `cmd/ledger` | 对离线账本重建全文与关系索引 |
| `cmd/redact-logs` | 清理历史运行日志中可能残留的凭据 |
| `cmd/tmpsession` | 本地临时会话令牌助手（读实例 `jwt.key`，不输出密钥） |
| `cmd/aopspike` | AOP 协议试跑探针 |
| `internal/` | 服务端实现：`api`、`ledger`、`project`、`lifecycle`、`decider`、`executor`、`board`、`collab`、`host`、`node`、`verifier`、`report`、`assets`、`ghmonitor`、`kb`、`kbsource`、`rules`、`rulesource`、`llmroute`、`opsledger`、`opsprobe`、`scope`、`traffic`、`skills`、`settings`、`store`、`web` 等 |
| `web/` | 控制台源码；`web/packages/ui` 与 `web/packages/theme` 是仓内源码包，不发布 |
| `scripts/` | 门禁、harness 构建 / 下载、race、安装、日志收集、文档检查与验收脚本 |
| `docs/` | 架构、关键机制、能力模块、运行页、各能力契约文档 |
| `internal/web/static` | 前端构建产物，入库；Go 用 `go:embed` 打进二进制 |

内核与本仓产品代码的分界、改内核文件的纪律见根目录 `FORK.md`；`scripts/check-fork-drift.sh` 逐文件比对内核文件与改名后的上游。

### 5.2 必须同级的检出

控制面编译时链接引擎与八个伴生模块，它们都不在本仓库。`go.mod` 的 `replace` 指向与本仓库**同级**的本地检出，缺任何一个，`go build`、`go vet`、`go test` 都无法解析依赖：

| 同级目录 | 内容 |
| --- | --- |
| `../cyber-harness` | 引擎 fork：Hub、scan 与 `cyber-audit` 的源码；构成（上游分支 + 产品补丁）见它的 `FORK.md` |
| `../4zops` | 远程操作模块（SSH / 数据库连接、GitHub 检索与规则、审计门） |
| `../4zwebshell` | 受管 webshell 模块 |
| `../4znotify` | IM 通知、投递引擎、飞书知识库发布 |
| `../4zcontrol` | 模型网关失败分类（`llmfail`）、运行窗口判定（`runwindow`）、WAF 识别判定与出站减速的载荷约定和节点扩展（`wafpolicy`、`extension/wafslowdown`） |
| `../4zfence` | 围栏类型与判定（范围规则表、实例红线；控制台一侧使用） |
| `../4zreport` | 引用核验、CVSS 评分、复现包、修复后复测、报告评测 |
| `../4zassets` | 资产实体模型、镜像存储、查询语言、覆盖度 |
| `../4zherald` | 发布信标：版本检测与 semver 比较、产物选择、SHA-256 校验 |

推荐的目录布局：

```text
work/
├── 4zrcin/
├── cyber-harness/
├── 4zops/
├── 4zwebshell/
├── 4znotify/
├── 4zcontrol/
├── 4zfence/
├── 4zreport/
├── 4zassets/
└── 4zherald/
```

harness 源码也可以单独放在任意目录，构建时用 `HARNESS_DIR` 指过去；不要把 harness 源码或二进制复制进本仓库。编译控制面本身仍然需要上面的同级检出。引擎模块一律解析到 `c1ayooo/*` 名下的镜像（见 `go.mod`），构建不从上游仓库取任何代码。

## 6. 构建与启动

### 6.1 环境要求

| 用途 | 依赖 |
| --- | --- |
| 构建或从源码运行控制面 | Go 1.26+、Git |
| 修改并重建 Web 控制台 | Node.js 24+、pnpm |
| 数据竞争检测 | C 工具链（`CGO_ENABLED=1` 与 gcc） |
| Windows 执行宿主 | Git for Windows 的 Bash 与 POSIX 工具 |
| 浏览控制台 | 现代浏览器 |

仓库已包含 Go 构建所需的前端产物；只构建或运行控制面时不需要 Node。

### 6.2 构建宿主

```bash
make harness                 # HARNESS_DIR 指向 harness 检出（默认 .build/harness-src，也接受同级 ../cyber-harness）
```

产出 `bin/cyber-harness`、`bin/cyber-scan` 与 `bin/cyber-audit`。`cyber-audit` 与上游发布版同构（`arsenal_embed`，三个审计工具打进二进制，运行期不联网）；工具包首次生成时从 GitHub 发布页下载约 31 MB，之后读 harness 检出内的缓存，需要外网时按本机惯例设置 `https_proxy` / `http_proxy`。等价的直接入口是 `scripts/build-harness.sh` / `.ps1`。已有发布产物时可以下载压缩包（URL 与可选 sha256 作为参数）：

```bash
scripts/fetch-harness.sh <hub-zip-url> <scan-zip-url> [hub-sha256] [scan-sha256]
```

在 `nodes.json` 里把节点登记为 `"audit": true` 后即可派发审计意图。Hub 在 NAT 后、需要远程节点反连时还要一个伴生二进制 `4zrouter`（gost fork）：从 [c1ayooo/4zrouter](https://github.com/c1ayooo/4zrouter) 发布页下载，或从同级检出自建 `make -C ../4zrouter linux-amd64`（产出 `../4zrouter/bin/4zrouter-linux-amd64`）。

### 6.3 构建与启动控制面

```bash
go build -o bin/zrcin ./cmd/zrcin
go build -o bin/zrcin-repair ./cmd/zrcin-repair   # 可选：离线修复

./bin/zrcin --addr 127.0.0.1:8080 --data ./data \
  --harness ./bin/cyber-harness --scan ./bin/cyber-scan
```

或从源码启动：

```bash
make run                    # 等价于 go run ./cmd/zrcin --addr 127.0.0.1:8080 --data ./data ...
./run.sh                    # 环境变量 ADDR / DATA / PROJECT / HARNESS / SCAN
```

```powershell
go build -o .\bin\zrcin.exe .\cmd\zrcin
.\bin\zrcin.exe --version
.\run.ps1                   # 参数 -Addr / -Data / -Project / -Harness / -Scan
```

Hub 在 NAT 后时，远程节点经中继反连：Hub 用 `4zrouter` 把本机接入端口反向发布到一台中继机，节点仍是主动外连方，控制面不需要公网入站：

```bash
# 中继机：开放 socks5 端口，冒号开头表示监听所有地址
4zrouter -L 'socks5://user:pass@:18443'

# Hub：指向中继，接入端口经中继发布
./bin/zrcin --addr 127.0.0.1:8080 --data ./data \
  -router-relay 203.0.113.10:18443 -router-auth user:pass -router-bin ./4zrouter
```

中继必须是 socks5：反向转发依赖 SOCKS5 BIND，`http://` 代理不支持 BIND，配置在启动时被拒绝。配置后启动日志里的「执行器接入地址 中继主机:端口」就是 join 命令（`server_url`）使用的主机，说明文字也按已发布口径给出。

### 6.4 命令行参数

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | HTTP 监听地址 |
| `-data` | `./data` | 实例根目录：项目、工具、模板 |
| `-project` | 第一个项目 | 启动时打开哪个项目 |
| `-harness` | zrcin 同目录及 `PATH` | `cyber-harness` Hub 路径 |
| `-scan` | Hub 同目录及 `PATH` | `cyber-scan` 节点路径 |
| `-harness-config` | `~/.cyber/cyber.yaml` | harness 用户配置；控制台「设置」直接读写它 |
| `-host-addr` | `127.0.0.1:18766` | 本机 Hub 监听地址，被占用时自动换空闲端口 |
| `-agent-api-base` | 由 `--addr` 推导 | scan 节点可达的控制面 URL；多机部署时显式设置 |
| `-model` | `CYBER_MODEL` | 模型名 |
| `-model-key` | `CYBER_API_KEY` | API key |
| `-model-url` | `CYBER_BASE_URL` | OpenAI 兼容端点 |
| `-max-runs` | `3` | 单项目并发意图运行数的实例默认值，0 为不限；项目可覆盖，实例默认值可在设置页在线调整 |
| `-max-workers` | `0` | 实例级并发运行上限，0 为不限；`purpose` 运行不计；可在设置页在线调整 |
| `-max-evidence` | `200` | 每次运行自动登记的证据文件数上限；交接声明的证据不受限 |
| `-timeout` | `0` | 单次运行墙钟上限，0 为不限 |
| `-idle-timeout` | `30m` | 无事件多久取消运行，0 关闭 |
| `-round-timeout` | `15m` | 指挥官单轮墙钟上限，超时按 canceled 截断 |
| `-heartbeat` | `5m` | 空闲心跳间隔 |
| `-debounce` | `3s` | 唤醒去抖窗口 |
| `-no-decider` | `false` | 只做账本与派发，不启动决策者 |
| `-require-host-ready` | `false` | 宿主未就绪就退出；默认降级启动控制台 |
| `-scope` | 空 | 新项目的授权范围，注入每份派发简报 |
| `-router-relay` | `ZRCIN_ROUTER_RELAY` | socks5 中继 `host:port`（或 `scheme://[user:pass@]host:port`）；Hub 经 4zrouter 把接入端口反向发布到中继，留空时 join 命令只给本机接入地址 |
| `-router-auth` | `ZRCIN_ROUTER_AUTH` | 中继凭据 `user:password`，也可写在 `-router-relay` 的 userinfo 里 |
| `-router-bin` | `ZRCIN_ROUTER_BIN` | 4zrouter 可执行文件，默认在 zrcin 同目录及 `PATH` 里找；配置 `-router-relay` 时必需 |
| `-skills` | 空 | 额外 harness skills，逗号分隔（名字或 `SKILL.md` 路径） |
| `-report-eval` | `false` | 挂报告评测的灌入与触发接口（`POST /api/eval/seed`、`POST /api/eval/report`），只用于临时数据目录的隔离实例；关着时两条路由是 404 |
| `-version` | — | 打印版本后退出 |

宿主没就绪时，控制面默认降级启动：API 与设置可用，但不派发新运行；在「设置 → 模型连接」修好后宿主自动重启。需要严格启动时加 `-require-host-ready`。

### 6.5 首次登录与健康检查

实例首次启动时在浏览器打开 `/setup` 创建操作员账号，之后经 `/login` 登录。脚本可用 `POST /api/auth/login` 换取 bearer token：

```bash
curl --fail --silent --show-error -X POST http://127.0.0.1:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"…"}'
curl --fail --silent --show-error http://127.0.0.1:8080/healthz
```

登录模型是单操作员账号：会话为 12 小时 JWT，cookie 带 `HttpOnly` 与 `SameSite=Lax`；改密码让全部旧会话失效；登录失败按来源 IP 限速。实例默认只监听 loopback，监听非 loopback 地址时启动日志会告警。

## 7. 控制台

控制台是 React SPA，两个壳：

- 项目壳 `/p/<project-id>/`：一次渗透测试的全部页面；
- 实例壳 `/g/`：跨项目页面，没有项目选择器。

页面用 `?view=<id>` 选中，合并页的内层 tab 用 `?tab=<id>`。例如：

```text
/p/<project-id>/?view=evidence&tab=traffic
/g/?view=github&tab=rules
```

两个壳共用一枚页头小标：上游有新版本时显示「有新版本」，本机把发布产物下载并校验完成后显示「待重启」，都跳到设置 → 版本与更新。检查失败不在页头提示，原因只写在版本面板里。

### 7.1 项目导航（11 项，3 组）

侧栏三个分组不带标题，按分隔线排列；概览页内含「概览 / 运行态势」两个 tab（运行态势是同一块 board 的大屏皮肤，不占侧栏一格）。

| 分组 | 页面 | 内容 |
| --- | --- | --- |
| 第一组 | 概览 | 关键指标、意图链路树、模型用量、运行态势大屏 tab |
| 第一组 | 图谱 | 意图、事实、证据的关系图；筛选、节点详情 |
| 第一组 | 会话 | 每个意图的执行会话与事件流 |
| 第一组 | 项目文档 | 起点、终点、内置约束三份文档的整篇编辑与修订历史；访问与交接材料（登录材料、浏览器接管）是页内 tab |
| 第二组 | 资产 | 本项目的资产库页：查询语言搜索、覆盖三态、候选、单位、导出与重建 |
| 第二组 | 证据 | 证据 / 事实 / 流量 / 漏洞四个 tab；事实按类型、撤回状态与来源意图浏览 |
| 第二组 | 战场知识 | 打法条目按状态与标签筛选、退役、归档 |
| 第二组 | 报告 | 预检、生成、下载；自动报告开关在生成设置卡 |
| 第三组 | 决策 | 决策记录 / 待你处理 / 记忆 / 审批记录四个 tab |
| 第三组 | 执行环境 | 会话 / 终端 / REPL / 工具调用 / 扫描作业 / 执行器六个 tab |
| 第三组 | 项目设置 | 项目概览与任务定义；范围规则、出口代理与派发默认值 |

### 7.2 实例导航（7 项）

| 页面 | 内容 |
| --- | --- |
| 态势 | 所有项目的运行与指挥官进度、节点健康 |
| 项目 | 新建、导入、导出（`.zrcinproj`）与删除项目 |
| 知识 | 世界知识 / 规则库两个 tab；知识含候选与远端知识源同步 |
| 漏洞库 | 实例级漏洞库，项目删除后保留；分类标签、批量改标、导出、CVSS 向量 |
| 情报 | GitHub 巡检：情报 / 规则 / 设置三个 tab，见下 |
| 应用目录 | MCP / 技能 / 工具 / 消息（通知通道与投递历史）四个 tab |
| 设置 | 模型连接 / 工具与扩展 / 出口与流量 / 运行与围栏 / 版本与更新 / 账号 |

### 7.3 GitHub 情报

`/g/?view=github`，三个 tab：

| tab | 内容 |
| --- | --- |
| 情报 | 巡检开关与周期、查询列表、线索列表、立即巡检 / 取消、重置基线、线索状态与审计 |
| 规则 | 检测规则表：逐条启停、改正则 / 名称 / 类别 / 级别 / 熵阈值、新增、删除、试跑、同步内置新增、恢复内置 |
| 设置 | 令牌池（掩码列表、增量增删）、查询与巡检参数 |

GitHub 情报是**实例级**监控：命中保存为**线索**，不进任何项目账本、不生成证据、不参与指挥官决策。操作员看过并接受之后，才由人决定是否带进某个项目。取回的第三方文件先按内容 SHA-256 进隔离区，再经 `cyber-audit` 审计；进程失败、超时、报告缺失或不可读一律按 `dangerous`（fail closed）。令牌原值只在 `tokens.json` 里，接口只返回掩码。线索可解析为远程连接候选，操作员选项目并确认后写入该项目台账。详见 [GitHub 情报](docs/gh.md)。

### 7.4 版本与更新

页头小标与「设置 → 版本与更新」读同一份状态。`GET /api/update/check` 用发布信标模块 `4zherald` 读 `c1ayooo/4zrcin` 的最新发布，结果缓存 30 分钟，`?refresh=1` 强制重取；`POST /api/update/prepare` 按本机 OS/arch 选产物，下载到 `<数据目录>/update/staging`（目录 0700、文件 0600）并核对 SHA-256。

状态只有四种：`unknown`、`up_to_date`、`update_available`、`check_failed`。`buildVersion` 还是 `dev` 的构建永远不报更新，从源码运行时不会出现假提示。检查失败时接口仍回 200 并带原因，页头不提示，原因原文写在面板里；只有连发布信息都没拿到时接口才回 502。

prepare 只做下载与校验：产物名过不了路径检查、大小超过 512 MiB、没有对应 SHA-256 或摘要不匹配都直接失败，成功后面板标「已校验·待部署」。替换文件与重启由部署流程执行，控制面不自我替换，也不在面板里声称做过。

`GET /api/version` 返回 `version`、`commit`、`build_time`、`dirty`；`zrcin --version` 打印版本与提交。

## 8. 关键机制

### 8.1 账本与证据

每个项目的 SQLite 账本保存意图、运行、事实断言、证据、回执、笔记、目标、持续指令、外部动作、操作员请求、打法、受管 webshell 台账、范围围栏表与项目文档修订；消息以 IOA 为准。工作区保存原件与会话材料。

- 意图按可独立验收的结果划分，同一意图同一时刻只有一个认领；认领与创建运行在同一事务完成。
- 事实有稳定 ID 与断言版本；更正产生新版本，撤回保留原记录与理由。证据原件按内容 SHA-256 存进案例目录的不可变对象库。
- 核验是绑定断言版本的追加记录：不改变事实、不改变断言版本，也不设事实状态。
- 账本 WAL + FULL 同步，同项目提交串行；当前事实可用全文索引筛选，历史分页读固定版本。
- 账本格式版本 19，只读写 19：更旧的数据目录拒绝打开，提示换新数据目录，没有迁移。
- 离线维护：`go run ./cmd/ledger --source <ledger.sqlite> --reindex` 重建派生索引，不改事实。

### 8.2 运行、恢复与停手线

- 派发检查项目状态、宿主与并发；启动对账收敛上个进程遗留的运行，因重启暂停的项目在对账成功后自动继续；操作员暂停、指挥官请求停止、目标完成待命保持暂停。
- 自动续跑只认传输层失败：按 10s / 30s / 90s 退避，每个意图最多 3 次；网关与节点这类共享依赖另有 30 秒 / 10 分钟 12 次的恢复频率上限。
- 带评估器的运行有评估停手线（`internal/evalstop`）：连续 K 轮（默认 2）没有新增验收证据、累计轮数达到意图上限或评估器报错时结束续轮，意图交回指挥官。
- 连续六个计入的决策轮没有新增验收证据时，决策日志提示一次；超时轮和交接轮不计入。
- 指挥官单轮失败按 30 秒起、逐次翻倍、不超过心跳间隔退避重试；宿主未就绪就交回心跳节奏。

### 8.3 通信、收件箱与交接

消息只存在 IOA：回复、引用与投递位置来自 IOA，不设已读回执、撤回或 ack。目标有活跃运行就直接投递，否则写项目作用域的哨兵地址，由目标下一次运行按参与者游标注入。操作员请求只登记为收件箱待办，不暂停项目；处理后决议以 IOA 消息回到指挥官。交接沿用原意图与已归档的进展，因暂停或重启中断时优先续接原会话，没有可续会话时拒绝续接并提供重试。

### 8.4 范围围栏与审批

- 项目范围规则表与实例红线由操作员逐条编写，存在控制面（账本行与实例设置）；它们用于资产入库前的登记复核与事后逐条只读核对，平台不预置拦截规则，未配置的项目不带围栏。
- 范围规则表没覆盖的越界在事后只读核对中逐条比对原文，只报不拦。
- 工具审批、JEV 与 LLM 裁判只放行被拦的单次调用，不改写授权边界；待审项在决策页「审批记录」处理。

### 8.5 资产、规则与世界知识

- **资产库**是项目所属的实体索引，事实只在项目账本；事实写入时单向镜像进本项目库——标题形状（IP / 域名 / `host:port` / URL）或 `entity_ref` 的 `host:` / `service:` 形式。扫描结果（gogo / neutron）与 HAR 可导入，服务资产可导出为 gogo 形工件与 Hub 资产面板互通。候选入库前按范围规则表与红线复核。
- **规则库**按种类目录保存指纹、POC、字典、spray、extract、workflow 等规则文件，来源是操作员写入、压缩包上传与远端规则源同步；扫描作业与派发简报直接读库内的 POC 目录。
- **世界知识**按 id 三层合并：内置（构建期从 `templates@master` 拉取）< 远端（知识源同步）< 本实例（操作员与模型发布）。每次派发把合并快照复制进案例目录的 `.zrcin/kb`，执行者读副本，指挥官经项目面 `GET /api/kb` 检索。

### 8.6 通知、报告与模型异常

- 通知按通道配置事件与内容字段，凭据掩码；GitHub 线索的 `github_finding` 是实例级事件。
- 报告以账本快照、项目文档和原件生成，只有漏洞与凭据两类结论入报告；引用的事实、断言版本与证据文件是硬校验。
- 报告评测（`zrcin-report-eval`）对固定合成样本跑真实生成并比较，只在评测模式（`--report-eval`）的隔离实例上进行，见[报告评测](docs/report-eval.md)；不属于本地 gate。
- 项目的 `auto_report` 开着时，漏洞首次申报出单漏洞稿、目标全部达成出整项目稿，推给第一个能接报告的通道（飞书知识库或钉钉/企微机器人直投）。
- 模型网关失败先交账号链切换账号；链上没有可用账号且失败类别是认证被拒、额度耗尽或请求超时时，项目暂停等操作员恢复。

## 9. 实例目录、备份与安全

默认实例目录是启动工作目录下的 `./data`，可用 `--data` 指定。典型内容：

| 路径 | 内容 |
| --- | --- |
| `projects/<id>/` | 单项目：`ledger.sqlite`（含 `-wal` / `-shm`）、`project.json`、`cases/`、`runs/`、`commander/`、`decisions.jsonl`、`assets/assets.db`、`metrics/`、`state.md` |
| `account.db` | 操作员账号库（单账号） |
| `jwt.key` | 实例签名密钥（会话与台账封存共用派生），权限 `0600` |
| `console.epoch` | 会话代次；改密码 / 吊销时递增 |
| `settings.json` | 模型连接与 Key 链、模型参数、实例红线、知识源与规则源设置等；含明文凭据 |
| `notify.json` | 通知通道与凭据（明文） |
| `nodes.json` | 节点与 token |
| `github-monitor.json`、`github/` | GitHub 情报配置、令牌池、规则副本、状态、线索账、隔离区与审计缓存 |
| `rules/`、`rules-source/` | 实例规则库与规则源同步清单 |
| `kb/`、`kb-source/` | 世界知识三层与本实例同步清单 |
| `skills/` | 实例技能库 |
| `host/`、`harness/`、`ioa/` | 宿主运行时配置、harness 材料与 IOA 状态 |
| `vulns/` | 实例级漏洞库 |
| `operator-actions.jsonl` | 操作员动作审计（含知识源与规则源同步等） |

**备份**：停止控制面后整目录复制，或用 SQLite 的在线备份方式复制各 `ledger.sqlite`；运行中直接拷贝 `-wal` 不完整的账本可能拿到不一致版本。项目也可导出为 `.zrcinproj`，导出会带走账本，其中可能包含范围规则、出口代理 URL 与封存凭据，交接归档时按敏感件处理。

**安全**：控制台账号等于本机 shell（提供宿主终端、REPL 与执行能力），默认只监听 loopback；对外部署必须置于 TLS 反向代理、强认证与来源限制之后。`data/` 默认被 gitignore，不要提交、打包上传或放进公开仓库；怀疑凭据泄露时立即轮换。细节见[安全策略](SECURITY.md)。

## 10. 开发与检查

### 10.1 前端

```bash
pnpm install
pnpm typecheck
pnpm test
pnpm build          # 输出到 internal/web/static
```

`pnpm build` 的结果入库；改了 `web/` 就必须重建并一并提交，否则 Go 二进制里的界面不是最新的。前端测试直接执行 `.ts`，需要 Node 运行时启用 TypeScript 支持（`node -p "process.config.variables.node_use_amaro"` 应为 `true`）。组件库在 `web/packages/ui` 与 `web/packages/theme`，源码包，不需要单独发布。

### 10.2 本地 gate

CI 与本地跑同一条 gate。`.github/workflows/ci.yml` 在 `master` 推送与每个 PR 上按 5.2 的布局检出控制面与伴生模块，装好 Go、Node 与 pnpm 后执行 `./scripts/gate.sh -no-model-probe`；检查项只在 `cmd/zrcin-gate` 里实现，workflow 不另写一套。`.github/workflows/release.yml` 由 `v*` 标签触发，交叉编译五个平台并发布带 `SHA256SUMS` 的资产。检查只有一份实现（`cmd/zrcin-gate`），`scripts/gate.ps1`、`scripts/gate.sh` 与 `make gate` 只是入口。

```bash
make gate
# 或
./scripts/gate.sh
```

```powershell
pwsh -File scripts/gate.ps1
```

gate 串行执行并逐步打印耗时，第一个失败即停：

1. `go build ./cmd/... ./internal/...`
2. `go vet ./cmd/... ./internal/...`
3. `go test ./cmd/... ./internal/... -count=1`（默认 `-timeout 20m`）
4. 前端 `pnpm --dir web typecheck`、`test`、`build`，并比较嵌入产物
5. `node scripts/check-docs.mjs`
6. vendored 代码漂移检查（AOP 生成代码 + IOA 协议源，见 [CONTRIBUTING](CONTRIBUTING.md#协议)）
7. 从 harness 检出构建 `cyber-harness`、`cyber-scan` 与 `cyber-audit`
8. 构建 `bin/zrcin` 与 `bin/zrcin-repair`
9. 写构建清单 `.build/build-manifest.json`

Go 命令不使用 `./...`：默认数据目录 `./data` 在模块内，真实测试会把目标源码落到 `data/projects/<id>/cases/…`，`./...` 于是在跑过项目的机器上必红。

需要部分检查时用显式开关：`-skip-web`、`-skip-harness`、`-manifest-only`、`-no-model-probe`，全部选项见 `go run ./cmd/zrcin-gate -h`。gate 默认对 active provider 发一次 `max_tokens=1` 的模型请求记录真实 model id；无配置或探测失败只记录原因，不使 gate 失败。清单只记录是否设置了 API key，不写入 key 本身。

内核文件的漂移另有一条独立检查：`scripts/check-fork-drift.sh` 逐文件比对内核文件与改名后的上游（纪律见根目录 `FORK.md`）。

### 10.3 数据竞争与文档

```bash
make race                                   # ./internal/api、lifecycle、verifier、store、decider、board、collab
node scripts/check-docs.mjs                 # 本地链接与标题锚点
```

`-race` 需要 cgo 与 gcc；Windows 无 gcc 时用 WSL / Docker，或安装 MinGW-w64。

### 10.4 构建清单

`.build/build-manifest.json` 记录源码与依赖版本、协议指纹、工具链与二进制摘要，用于核对产物来源；不包含 API key，记录本机路径，不提交。

### 10.5 世界知识内置层

```bash
make kb-fetch                  # 预览：打印提交、条目数与将被删除的过期 JSON
make kb-fetch KB_COMMIT=1      # 写入 internal/kb/assets/entries，并删除远端已不存在的条目
```

条目数据在 `c1ayooo/templates` 的 `master` 分支（`entries/<id>.json`），本仓只保留构建暂存，JSON 被 gitignore。写入后重新 `go build` 才会打进二进制；运行期同步走控制台 `/api/kb/source`，写实例数据目录的远端层，不动构建暂存。

### 10.6 与 harness 的集成测试

需要宿主集成测试时显式设置：

```bash
export ZRCIN_HARNESS_BIN=/path/to/cyber-harness
export ZRCIN_SCAN_BIN=/path/to/cyber-scan
export ZRCIN_AUDIT_BIN=/path/to/cyber-audit   # 可选：用严格解析器校验审计运行文档
```

未设置时相关测试跳过。它们不替代 gate 的 harness 重建与清单记录。隔离验证与浏览器脚本见 [scripts/acceptance/README.md](scripts/acceptance/README.md)。

## 11. 维护命令

| 命令 | 用途 |
| --- | --- |
| `make gate` | 完整本地门禁 |
| `make manifest` | 只写 `.build/build-manifest.json` |
| `make harness` | 从 `HARNESS_DIR` 构建 Hub、scan 与 audit |
| `make repair` | 构建 `bin/zrcin-repair` |
| `make web` | 安装依赖并重建前端 → `internal/web/static` |
| `make kb-fetch` | 拉取世界知识构建暂存 |
| `make run` | 从源码启动控制台 |
| `make test` | `go test ./cmd/... ./internal/...` |
| `make race` | 数据竞争检测 |
| `make fmt` | `gofmt -w cmd internal` |
| `make clean` | 删除 `bin/` |

离线修复交接游标（控制面停止、项目暂停时）：

```bash
go build -o bin/zrcin-repair ./cmd/zrcin-repair
./bin/zrcin-repair --project <项目绝对目录> --intent <意图ID>            # 预览
./bin/zrcin-repair --project <项目绝对目录> --intent <意图ID> --ingest   # 补写入账
```

不带 `--commit` 时只预览不写回；参数与输出字段见[关键机制详解](docs/02-key-mechanisms.md#5-离线核对与修复)。

其他脚本：

| 脚本 | 用途 |
| --- | --- |
| `scripts/gate.sh` / `scripts/gate.ps1` | gate 的薄入口 |
| `scripts/build-harness.sh` / `.ps1` | 从源码构建宿主 |
| `scripts/fetch-harness.sh` / `.ps1` | 下载已构建的 Hub / scan 并校验 sha256 |
| `scripts/check-fork-drift.sh` | 内核文件与改名后上游的逐文件漂移比对 |
| `scripts/race.sh` / `.ps1` | race 检测入口 |
| `scripts/install-local.sh` / `.ps1` | 把候选目录里的程序原子替换进 `bin/`，不启动服务、不碰运行数据 |
| `scripts/check-docs.mjs` | 文档链接与锚点检查 |
| `scripts/check-commander-failures.py` | 指挥官失败记录检查 |
| `scripts/collect-run.ps1` | 收集运行材料 |
| `scripts/watchdog.ps1` | 外部看护：只读项目状态并记录观察 |
| `scripts/rotate-key-runbook.ps1` | 轮换密钥的操作手册 |

## 12. 文档索引

| 文档 | 内容 |
| --- | --- |
| [核心架构](docs/01-architecture.md) | 系统边界、运行模型、账本与证据、恢复、会话交接、宿主与模型、核验与报告、工具审批、节点、协议接触面、流量与资产 |
| [关键机制详解](docs/02-key-mechanisms.md) | 账本事务、证据核验、通信与观测、交接恢复、离线修复 |
| [能力模块](docs/03-capability-modules.md) | 各仓分工、逐项现状、边界与未做的能力 |
| [运行页](docs/04-unified-console.md) | 运行页、事件流、操作员下发与收件箱 |
| [核心架构对照](docs/07-core-architecture-comparison.md) | 旧核心与当前架构的隔离 A/B 观察（研究笔记） |
| [行为对照](docs/08-saker-vs-4zrcin-behavior.md) | 同一模型下的实时行为观察（研究笔记） |
| [跑批观察](docs/09-bench-run-observations.md) | 基准运行观察（研究笔记） |
| [CTF 蜂巢观察](docs/ctf-swarm-observations.md) | CTF 场景观察（研究笔记） |
| [工具契约与提示词](docs/prompt-and-tool-contract.md) | 工具定义与提示词的职责划分、输入输出规范、验收与反模式 |
| [GitHub 情报](docs/gh.md) | 数据目录、查询与基线、线索账、检测规则、令牌池、审计门、通知与接口 |
| [规则库](docs/rules.md) | 目录与种类、来源、远端规则源与接口 |
| [世界知识](docs/kb.md) | 三层归属、运行期同步、构建期拉取、上限与边界 |
| [通知中心](docs/notify.md) | 通道配置、事件、内容选择、自动报告、投递引擎与出网守卫 |
| [资产库](docs/assets.md) | 与账本的关系、存储、覆盖度、单位归属、范围复核与接口 |
| [远程操作](docs/ops.md) | 连接台账、HTTP / WS 面、执行通道与已知限制 |
| [WebShell](docs/webshell.md) | 台账、凭据封存、HTTP 面与命令通道 |
| [4zreport 接入](docs/4zreport.md) | 复现包、修复后复测、CVSS 评分、复核记录的引用核验 |
| [4zcontrol](docs/4zcontrol.md) | 模型失败分类、账号链的暂停口径、运行窗口与 WAF 识别（含出站减速） |
| [报告评测](docs/report-eval.md) | 隔离实例、样本灌入、触发、记录与比较 |
| [贡献指南](CONTRIBUTING.md) | 环境、构建前提、gate、race、harness、协议与变更要求 |
| [协作约定](AGENTS.md) | 设计取向与协作底线 |
| [界面规范](UI%20DESIGN.md) | 令牌、组件边界、状态规则与验收清单 |
| [安全策略](SECURITY.md) | 部署边界、登录模型、数据目录敏感内容与漏洞报告渠道 |

## 13. 许可与第三方

项目以 [AGPL-3.0](LICENSE) 发布。第三方内容与许可见 [NOTICE](NOTICE)；控制面内核来自 `kksty/saker`（AGPL-3.0），引擎 fork 基于 `kksty/cyber-harness` 的 `saker/fixes` 分支（两者都只作来源说明，构建全部取自 `c1ayooo/*` 的镜像与同级检出，见 `go.mod` 与 `../cyber-harness/FORK.md`）；世界知识条目来源为 `c1ayooo/templates` 的 `master` 分支；内置 GitHub 检测规则摘自 gitleaks（MIT）并改写；运行态势的设计来源 `web/public/agent-display/` 按 PolyForm Noncommercial 1.0.0 保留。

4zrcin 只用于你自己拥有或已取得明确书面授权的渗透测试目标。未授权访问、越权测试与由此产生的后果不在本项目支持范围内。
