# 远程操作契约（外壳这一侧）

远程操作把台账里的 SSH 与数据库连接用在执行器上：SSH 终端、文件浏览与上传下载、数据库客户端（目录 / 浏览 / 查询 / 历史）。每次操作都记账。协议库、连接校验与执行体在独立模块 `c1ayooo/4zops`；本文只写外壳负责的部分：连接台账、HTTP/WS 面与执行通道。

控制台前端目前没有远程操作界面：这一侧有操作员的项目面 HTTP / WebSocket 接口，以及 harness 会话的参与者面 HTTP 接口（见[已知限制](#已知限制)）。

## 连接台账

`internal/opsledger`，落盘在项目 case 目录的 `.ops/connections`（0600，临时文件 + rename 原子替换），不进账本数据库。操作员的显式登记就是这份连接的授权声明。

- 行内凭据经 `opsledger.WebShellSealer`（实例签名密钥派生的 AES-GCM）封存，封存块与连接 id 绑定；密钥轮换后旧行解封失败，详情接口报 409「请重新登记」，不做兜底。列表不隐藏这样的行，只把凭据位换成 `credential_error` 说明。
- 并发写由 `opsMu` 串行化；修订号（`revision`）冲突用 `ops.ErrConflict` 回 409。
- **写开关**（`allow_write`）及其每次切换的审计内嵌在台账行里，开关各记一条 `ops_write_enabled` / `ops_write_disabled` 动作，历史接口回传切换记录。
- 存活探测的结果（指纹、版本或失败原因）写进台账行，不动修订号。
- 查询历史独立落在 `.ops/query-history.jsonl`，含失败查询与被拒写的原文及原因。

## HTTP/WS 面

下表全部挂在项目面（`/p/<项目>/api/…`），只有操作员能调；harness 会话看不到这个段（404）。模型会话另有参与者面（`/agent/<项目>/api/…`），只暴露连接列表和登记两条路由。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/api/ops/connections` | 列表（含明文凭据视图，no-store）/ 登记，201 |
| GET/PUT/DELETE | `/api/ops/connections/{id}` | 详情（明文凭据）/ 修改（revision 乐观锁）/ 删除（只删台账文件） |
| POST | `/api/ops/connections/{id}/probe` | 存活探测（指纹与版本入台账行） |
| POST | `…/{id}/catalog` `browse` `query` | 数据库目录 / 浏览 / 查询 |
| GET | `…/{id}/history`；POST `…/history/{query}/rerun` | 查询历史（默认 50 条，上限 200）与重跑；重跑不带 `node_id` 时沿用原记录的执行器 |
| POST | `…/{id}/files/list` `mkdir` `rename` `delete` | SSH 文件目录操作 |
| GET | `…/{id}/terminal` | SSH 终端（WebSocket；终端帧协议与执行器终端相同） |
| GET | `…/{id}/files/transfer` | 文件上传下载（WebSocket，`direction` + `path`，上传需声明 `size`） |
| GET | `/api/ops/actions` | 最近操作记录，只含 `ops_` 前缀的动作，默认 200 条、上限 500 |

### 参与者面

`/agent/<项目>/api/ops/connections` 的 GET / POST 给 harness 会话使用：身份由 collab token 解析，不读请求体里的来源或运行编号。GET 返回同一批台账行的元数据视图，凭据位永远为空；POST 只接受连接字段与凭据，把 `source.kind` 固定为封闭来源 `model`、`source.run_id` 和台账 `source_run_id` 取当前 `run_id`，封存后写进同一份台账。两次响应都是 no-store + nosniff，且不带明文凭据；没有身份或空 `run_id` 回 401。详情、修改、删除、探测与操作仍只在项目面。

列表与详情回明文凭据，响应 no-store + nosniff；登记、修改与操作的响应不带凭据。

错误语义：404 行不存在或记录不可重跑，400 参数非法或连接种类不符，409 revision 冲突或凭据无法解封，502 操作没能送到执行通道，503 节点没有装配 4zops 执行体或本实例没有执行通道；操作到达执行体并返回结果（包括对端报错）一律 200。查询已执行但查询历史写入失败时回 500「查询已执行，但查询历史写入失败」。

## 执行通道

`opsprobe.Runner`（`internal/opsprobe`）：任务写成 `.ops/tasks/` 下的一次性票据（0600），经节点的 AOP 终端端点开一个 `ssh`（终端 / 文件）或数据库（`!ops` 命令）会话执行，解析回执 JSON。等待上限 75 秒，票据里带同样的过期时间；超时操作可能已执行，不自动重试。

- 探测、查询与文件操作走 `!ops <op> --task <file>` 命令通道（AOP 控制会话，每个任务新开、用完即关）。数据库操作派发前先过模块级的任务校验；文件操作的路径原样转发，路径规则归执行体。
- SSH 终端与文件传输开 kind=`ssh` / `file` 的 AOP PTY，票据路径作为 opener 参数。
- **SSH 终端按「连接 @ 节点」保留**：会话在节点上，浏览器断开只是分离；重开即重新附着并回放最近 64 KiB 输出。同一连接的第二个终端被拒绝。
- **终端命令记账**：按回车切分，每条记一条 `ops_ssh_command`，只记命令原文（截 80 字节）与该段输出的字节数，不记输出正文。
- **传输保护**：上传超过声明的 `size` 即中止且不在目标上生成文件；节点报告的完成字节数与元数据不符时不按成功记账；每次传输恰好记一条 `ops_file_upload` / `ops_file_download`。事件帧为 `ready` / `meta` / `progress` / `done` / `error`，上传上限随 `ready` 帧下发。
- 隧道节点的指令通道（`TunnelRunner`）接口保留但未接线：直连节点即用，隧道节点待接入后支持。

**节点侧执行体**在引擎 fork 上装配（`../cyber-harness/FORK.md` 的 patch 33）：`4zops/extension` 无条件装配进 scan 节点，提供 `ssh` / `file` 的 PTY opener 与 `ops` 命令；GitHub 检索与连接登记两个模型工具由 `agent.tools` 选择。`ops` 命令带操作者直连命令的上下文标记（patch 34），只在控制面的直接命令通道里可调，模型 shell 调不动它。节点没有装配执行体时，接口如实回答 503，不静默失败。模块文档：<https://github.com/c1ayooo/4zops/blob/main/docs/ops.md>。

## 已知限制

- 控制台前端没有专门的远程操作界面：终端与传输的 WebSocket 已挂在项目面，操作员目前直接调接口；控制台唯一接线的入口是 GitHub 线索的「登记为连接」（见 `docs/gh.md`）。
- 凭据事实的自动落地（cred fact → 连接台账）与未分类凭据事实预填未实现；会话发现的连接由会话在参与者面显式登记，操作员仍可在项目面手工登记。GitHub 线索只解析为候选，操作员选项目并确认后才走项目面登记，不自动落地。
- 执行不再二次判范围，也没有实例围栏检查：登记连接即操作员对目标主机的授权声明。
