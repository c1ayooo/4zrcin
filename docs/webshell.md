# WebShell 契约（外壳这一侧）

受管 webshell 是项目的**控制状态**：一份台账（地址、协议、封存的连接凭据、存活状态），加执行面——操作员在控制台直接操作，执行回合里的模型经 harness 工具操作。两条路共用同一套操作词表与同一本台账，所以两边读到的状态不会漂移。

协议客户端、操作词表、凭据封存器与模型工具都是独立模块 `c1ayooo/4zwebshell` 的内容，那份仓有自己的完整文档。本文只写外壳负责的部分：台账、两套 HTTP 面与命令通道执行。

## 台账

`internal/store/shell.go`，落在项目账本里（schema 版本 18）。与 operator requests 同类：记账不唤醒指挥官、不进内容摘要（`flushNoRev`）。

- **身份是地址**：同一 URL 在存活期间只能有一行；`removed` 之后地址释放，可在同路径投放新壳。
- 行的类型、协议、来源、状态都是封闭集合；v2 壳必须有封存凭据，缺了在写入时就拒绝，而不是等到第一次操作才失败。
- 只有操作**证明**了的事实才写状态：存活检查定存活、成功的命令执行记存活、自删除以独立复核为准；失败的命令执行不改变存活状态（命令可能在健康的壳上失败）。`last_output` 与 `last_checked` 随操作更新。

## 凭据封存

凭据（v2 的通信密钥、legacy 的连接口令）以整个 `webshell.Credential` 的 JSON 经 `webshell.Sealer` 封存后进台账；密钥由实例签名密钥派生（`cmd/zrcin/shell_wiring.go`），重启后的进程解得开上一个进程封的行。

- 实例密钥轮换后旧行解封失败，接口报 409「请重新登记」，不做兜底。
- **视图不含凭据**：列表、详情、操作响应都没有 `secret` 字段，接口面看不到密文。
- 明文只经 `GET /api/shells/{id}/credential` 交给需要自己执行壳的模型工具（响应 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`）。
- 明文凭据允许出现的地方只有两处：封存与解封的瞬间、命令通道的一次性票据文件（case 目录内 0600，执行前删除）。它不进 argv、不进日志、不进回执。

## HTTP 面

两套面，同一本台账：

**项目面**（`/p/<项目>/api/…`，操作员与指挥官会话）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/shells` | 列表（视图无凭据） |
| POST | `/api/shells` | 登记：不给凭据 = 生成新 v2 壳（响应带部署文件，**只显示这一次**，复制后手工投放）；给 key/carrier/password = 接入已有壳（legacy 协议只用于接入，不新造） |
| PUT | `/api/shells/{id}` | 改名称/节点/备注（身份字段不可改） |
| DELETE | `/api/shells/{id}` | 只删台账行，不动目标文件 |
| POST | `/api/shells/{id}/op` | 在执行节点上跑一个操作 |

**参与者面**（`/agent/<项目>/api/…`，会话以每回合身份调用）：`GET /api/shells`（列表）、`GET /api/shells/{id}/credential`（连接材料）、`POST /api/shells`（登记，来源记 `model`，`run_id` 取自身份）、`POST /api/shells/{id}/outcome`（模型工具自己执行了操作后回写观察；服务端用与操作员路径**同一套**判定更新状态，同一个壳不会在两个面上读出不同的存活）。项目面上整个 `shells` 段对会话隐藏，会话只走参与者面。

错误语义：请求级问题用错误状态——404 壳不存在，400 参数非法或没有可用执行节点，409 地址重复或凭据无法解封，503 本实例没有封存器或节点指令通道，502 操作没能送到执行路径；操作到达执行路径并返回结果（包括壳自己报错）一律 200，响应带 `result` 与 `error`。

## 执行：命令通道

`POST /api/shells/{id}/op` 的执行节点按顺序取：请求里的 `node_id` → 壳绑定的节点 → 本机（默认执行点）。当前实现覆盖**本机与直连 AOP 节点**——命令通道（`internal/api/shell.go`）：

- 控制台把操作写成 case 目录里的一次性票据（`<case>/.shells/<请求id>.json`，0600），在该节点宿主的控制会话上发 `!"${ZRCIN_BIN:-<zrcin>}" shell run --task …`（`cmd/zrcin/shell_cli.go` 的执行端；`maybeShellCLI` 在服务端 flag 之前接管）。scan 进程里的执行器读票、**先删票再执行**、输出一条回执 JSON。
- 控制会话标记（endpoint、session、cursor）按节点存放在 case 目录（`.shells/control-session-<节点>.json`），跨重启复用；失效重开一次，命令失败即最终失败（操作可能已执行，不自动重试）。
- 前提是与控制台共享项目目录、且节点能解析到 zrcin 可执行文件。
- 等待上限 `shelltask.Wait`（75 秒）；超时后操作可能仍在目标上继续。

隧道节点的指令通道（`enroll.Service.RunShell` 长轮询、`/node/result` 回执）**尚未接线**：`ShellRunner` 留空，指向非直连节点的操作按 400/503 报错，不静默失败。

## 外壳怎么用这个模块

`go.mod` 以 `replace => ../4zwebshell` 指向本地检出。外壳只 import 模块的 `webshell/` 包（协议客户端、操作词表、`Sealer`、结果类型，纯标准库）——台账、两套 API、票据执行器由外壳自己实现，不依赖模块里的 `tools/`（模型工具）与 `extension/`（引擎装配）。

引擎仓（cyber-harness）在 `pkg/assembly` 里把 `4zwebshell/extension` 装配进每个 scan 节点：模型工具在会话进程里自己执行操作（流量同样从节点发出），台账经参与者 API 以会话自身身份读写。按需拉取：只有真正执行该壳的路径才拿到那一把明文。

**节点侧运行时的完整细节**（协议实现、操作词表）见 4zwebshell 仓的文档：<https://github.com/c1ayooo/4zwebshell/blob/main/docs/webshell.md>。

## 已知限制

- 操作员直达路径覆盖**本机、直连 AOP 节点**（命令通道，要求共享项目目录与节点侧 zrcin 可解析）；隧道节点等指令通道接入后支持。
- 等待超时（75 秒）后操作可能仍在目标上继续；不自动重试。
- legacy 壳不能自删除，只能人工删除后从台账移除。
- 文件写入一次一块、无二进制上传界面（文本写入经 base64 传输，二进制需走命令或模型工具）。
