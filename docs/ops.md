# 远程操作契约（外壳这一侧）

远程操作把台账里的 SSH 与数据库连接用在执行节点上：SSH 终端、文件浏览与上传下载、数据库客户端（目录/浏览/查询/历史）。每次操作都记账。协议库、连接校验与执行体在独立模块 `c1ayooo/4zops`；本文只写外壳负责的部分：连接台账、HTTP/WS 面与执行通道。

## 连接台账

`internal/opsledger`，落盘在项目 case 目录的 `.ops/connections`（0600，临时文件 + rename 原子替换），不进账本数据库。与 webshell 台账同类：操作员的显式登记就是这份连接的授权声明。

- 行内凭据经 `opsledger.WebShellSealer`（实例签名密钥派生的 AES-GCM）封存；密钥轮换后旧行解封失败，接口报 409「请重新登记」，不做兜底。
- 并发写由 `opsMu` 串行化；修订号（revision）冲突用 `ops.ErrConflict` 回 409。
- 查询历史独立落在 `.ops/query-history.jsonl`，含失败查询原文与原因。

## HTTP/WS 面

全部挂在项目面（`/p/<项目>/api/…`，操作员与指挥官会话）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/api/ops/connections` | 列表（含明文凭据视图，no-store）/ 登记 |
| GET/PUT/DELETE | `/api/ops/connections/{id}` | 详情（明文凭据）/ 修改（revision 乐观锁）/ 删除 |
| POST | `/api/ops/connections/{id}/probe` | 存活探测（指纹与版本入台账行） |
| POST | `…/{id}/catalog` `browse` `query` | 数据库目录 / 浏览 / 查询 |
| GET | `…/{id}/history`；POST `…/history/{query}/rerun` | 查询历史与重跑 |
| POST | `…/{id}/files/list` `mkdir` `rename` `delete` | SSH 文件目录操作 |
| GET | `…/{id}/terminal` | SSH 终端（WebSocket；终端帧协议与节点终端相同） |
| GET | `…/{id}/files/transfer` | 文件上传下载（WebSocket，`direction` + `path`，上传需声明 `size`） |
| GET | `/api/ops/actions` | 最近操作记录 |

列表与详情回明文凭据（操作员明确要求不遮蔽），响应 no-store + nosniff；操作响应不带凭据。错误语义：404 行不存在，400 参数非法或连接种类不符，409 revision 冲突或凭据无法解封，502 操作没能送到执行通道；操作到达执行体并返回结果（包括对端报错）一律 200。

## 执行通道

`opsprobe.Runner`（`internal/opsprobe`）：任务写成 `.ops/tasks/` 下的一次性票据（0600），经节点的 AOP 终端端点开一个 `ssh`（终端/文件）或数据库（`!ops` 命令）会话执行，解析回执 JSON。等待上限 75 秒；超时操作可能已执行，不自动重试。

- 探测/查询/文件操作走 `!ops <op> --task <file>` 命令通道（AOP 控制会话）。
- SSH 终端与文件传输开 kind=`ssh`/`file` 的 AOP PTY，票据路径作为 opener 参数。
- 隧道节点的指令通道（`TunnelRunner`）接口保留但未接线：直连节点即用，隧道节点待 enroll 接入后支持。

**节点侧执行体**是 cyber-harness 的 `pkg/assembly` 装配项：`4zops/extension` 提供 `ssh`/`file` 的 PTY opener 与 `ops` 命令。节点二进制没有装配它时，接口如实回答 503「节点没有装配 4zops 执行体」，不静默失败。

## 已知限制

- 凭据事实的自动落地（cred fact → 连接台账）与未分类凭据事实预填未移植：连接目前只经操作员手工登记。
- 项目范围规则与实例围栏检查未移植（基准仓无该机制）：登记连接即操作员对目标主机的授权声明，执行不再二次判范围。
