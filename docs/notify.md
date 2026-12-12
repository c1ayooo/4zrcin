# 通知中心

通知中心把控制面产生的事件推到操作员配置的通道：钉钉、飞书、企业微信、Telegram、邮件或任意 Webhook。它是**实例级**功能——通道、开关与投递历史都属于实例，不按项目划分；事件靠自身携带的项目名区分来源。

实现分两层：`4znotify` 模块（同级检出，`go.mod` replace 组合）承载通用能力——`notify` 包（配置存储、投递引擎、渠道、渲染与出网守卫）、`feishudoc` 包（飞书知识库文档发布）与自动报告的发布编排；本仓库的 `cmd/zrcin/notify_api.go` 把它接到实例面 `/api/notify/*`，`cmd/zrcin/feishu_report.go` 负责触发点编排（绑定项目的报告管线），控制台页面是 `web/src/views/Notifications.tsx`，作为第三 tab 并入应用目录（`/g/?view=apps&tab=notifications`）；旧路由 `/g/?view=notifications` 是落到该 tab 的别名。模块自身的机制文档与设计底线见 `../4znotify`（AGENTS.md、docs）。

## 配置

全部配置落在数据目录的 `notify.json`：

| 字段 | 含义 |
| --- | --- |
| `enabled` | 总开关，默认开 |
| `base_url` | 面板回链地址：消息里「在平台中查看全部」指向的控制台地址 |
| `digest_minutes` | 汇总周期，1–1440 分钟，默认 30 |
| `channels[]` | 通道数组，每条含连接参数、接收内容、投递模式与限流 |

- 文件不存在时按默认值创建并写盘；写入走临时文件 + rename，权限 0600。
- **凭据明文落盘**：机器人 webhook、加签密钥、SMTP 口令、Telegram bot token 都以明文存放在 `notify.json` 里，接口回显时才掩码。这个文件要按凭据文件对待，备份与导出数据目录时一并考虑。
- JSON 解析失败不阻断启动：进程内按默认空配置运行，损坏文件留在磁盘上，直到下一次保存配置时被覆盖。其他读取错误让实例以「没有通知」启动，`/api/notify/*` 全部回 503，原因写在启动日志里。

## IM 双向网关

通知中心（应用目录「通知」tab）同时承载 IM 双向接入。配置跟通道一起存在 `notify.json` 的 `im_bot` 段，读回只给 `*_set` 布尔；掩码 `***` 表示保留服务端原凭据，空串表示清除。飞书是唯一可沿用通知表单配置的平台：`im_bot` 没填任何飞书凭证时，IM 实际使用第一条启用的飞书通知通道（`mode: app`）的 `app_id/app_secret`；`/api/notify/im` 回显 `feishu.source=notify-channel` 与来源通道 id/名称，密钥只在服务内部传递，不回传浏览器。保存即停旧循环、起新循环，不需要重启进程（二进制本身当然要先载入）。

- 飞书、钉钉走平台 WebSocket 长连接，Telegram 用官方 Bot API 长轮询（该平台没有 bot 侧 WebSocket），企业微信走 `/api/im/wecom/callback` 回调（Token/AESKey 自验签，鉴权层只放行这一条公开路径）。协议层改编自同级 `../4zreco/internal/imhub`（AGPL-3.0，与本项目一致；已在源码注明来源），会话与任务模型换成 4zrcin 的项目绑定与助手回合。
- 每个 IM 聊天（platform + chat_id）用 `/project <项目 id>` 绑定一个项目；`/project` 列项目，`/project off` 解绑，`/help` 给指令说明。没绑定的聊天只回绑定提示，不会调用模型。
- 普通文本走项目自己的 `purpose=console` 助手回合（`POST /api/console/messages` 的同一实现）：先给「收到，正在处理…」，回合结束后把最终回复发回聊天。助手产生的意图草案会登记进账本，IM 里只回条数与「需要在 web 控制台逐条确认后才会派发」——**IM 不确认草案、不派发意图**。
- Telegram 的轮询游标在 `<data>/im-telegram-offsets.json`，属于运行态而非配置，重启最多重放一个轮询窗口。
- 实例接口：`GET/PUT /api/notify/im`（配置、状态、项目列表），`POST /api/notify/im/test`（测试发送）。
- 配置界面是应用目录「通知」tab 里的「IM 双向助手」面板（`web/src/components/ImConfigPanel.tsx`）：四平台按卡片分组，开关与凭据、Telegram proxy、企微回调地址、聊天→项目绑定、测试发送都在同一 tab；已保存凭据显示 `***`，原样回传即保留，清空即删除。飞书卡片在 `source=notify-channel` 时只显示来源通道、脱敏 App ID 与密钥已配置，不重复填写凭证，编辑走通知通道的 `ChannelDialog`；保存 IM 只提交开关与绑定，不把派生值写回 `im_bot`。应用目录「应用」tab 的飞书/钉钉/企业微信卡片读同一份状态，「配置接入」跳到 `?view=apps&tab=notifications&im=<平台>`，通知 tab 据 `im` 定位并短暂高亮该平台的 IM 卡片。掩码换算只在 `web/src/lib/notify-fields.ts`，保存走上列两个接口，不重启进程。

## 事件

事件载荷是事发当时的快照：`kind`、关联对象 `ref_id`、`project_id`（实例级事件为空）、`title`、`severity`、`summary`，部分事件还带结构化字段 `details`（见[通知内容选择](#通知内容选择)）。引擎不回查业务表，快照里没有 run id 或事实 id。

| 事件 | 中文名 | 级别 | 触发点 |
| --- | --- | --- | --- |
| `vuln_recorded` | 漏洞入库 | 有 | 一条漏洞事实在本项目**首次**申报时（`cmd/zrcin/hub.go` 的 `recordVuln`） |
| `github_finding` | GitHub 敏感信息 | 有 | GitHub 情报监控落库，见 `docs/gh.md` |
| `project_completed` | 目标达成 | 无 | 项目全部目标关闭、自动暂停时（decider `Settled` → `AutoPause`，`cmd/zrcin/hub.go`） |
| `model_fault_pause` | 模型异常暂停 | 有（high） | 项目因模型故障（认证被拒、额度耗尽、请求超时）自动暂停且账号链未吸收时；同一故障连续出现只发一次，因模型故障暂停期间换成新的故障类别（如额度耗尽后到达认证拒绝）会为新类别再发一次，恢复运行后复位（`internal/api/provider_failure.go` 的 `pauseForProviderFailure`，hub 经 `ModelFaultPauseNotify` 接到 notifier） |
| `node_unhealthy` | 节点异常 / 节点恢复 | 无 | 节点健康状态翻转时，变差与恢复都发（`cmd/zrcin/nodehealth.go` 的 `OnFlip`） |
| `intent_failed` | 意图失败 | 无 | 无 |
| `run_failed` | 运行失败 | 无 | 无 |
| `model_stall` | 模型停摆 | 无 | 无 |
| `guardrail_pending` | 审批待处理 | 无 | 无 |
| `attention_required` | 需要关注 | 无 | 无 |
| `node_online` / `node_offline` | 节点上线 / 节点离线 | 无 | 无 |
| `node_deploy` / `node_destroyed` | 节点部署 / 节点销毁 | 无 | 无 |
| `node_degraded` / `node_healthy` | 节点降级 / 节点恢复 | 无 | 无 |

「触发点：无」的事件只有声明与界面上的勾选项，控制面里没有任何地方发出它们（见[已知限制](#已知限制)）。有触发点的是 `vuln_recorded`、`github_finding`、`project_completed`、`node_unhealthy` 与 `model_fault_pause`。

## 通知内容选择

部分事件（目前只有 `github_finding`）除标题与摘要外还携带结构化字段，如类别、规则、仓库、路径、命中片段等。通道用 `details` 选择把哪些字段带进通知正文：

- `details` 为空或缺省 = 全部带上。
- 非空 = 只带列出的 key，字段顺序按事件自身的字段序。
- 未知 key 在投递时直接跳过，不报错；保存时只接受 `/api/notify/meta` 的 `event_details` 目录里声明过的 key，未知 key 返回 400 并列出可选值。空数组是合法值。
- 每个字段渲染成「标签：值」一行，追加在摘要之后；单个值压成单行并截断到 300 字节，整段字段上限 2000 字节，超出后不再追加。

`event_details` 目前只声明 `github_finding` 的目录：`category`（类别）、`rule`（规则）、`severity`（级别）、`repo`（仓库）、`path`（路径）、`commit`（提交）、`url`（链接）、`snippet`（命中片段）、`secret`（原值）、`audit`（审计结论）。目录由 `cmd/zrcin/notify_api.go` 的包内静态函数提供，后续可随事件扩展。

## 自动报告

自动出稿的开关在项目上（报告页「生成设置」卡里的「自动生成报告」），不在通知通道里：开着的项目在两类时点自己出稿，关着只手动生成。时点是**单漏洞**（达到可接收报告通道的级别门槛，与通知 fan-out 同一套 `Match` 判定，体例 `zrcin-vuln-report`）与**目标达成**（全部目标关闭自动暂停后的整项目报告）。通道只提供目的地，按能力分派：

- **飞书应用模式**：报告写入知识库（按项目分节点），把操作员加为可编辑协作者，推送一张带文档链接的卡片。`wiki_space` 非空才算报告目的地，保存时做只读活体校验（解析空间与父节点），失败 400 拒绝保存——**应用必须先被加入知识库空间**。
- **钉钉 / 企业微信机器人**：实现了 `4znotify` 的 `AutoReporter` 接口，报告全文按行拆条直投群（钉钉每段 ≤20KB、企微 ≤4KB 硬上限），每段带「（续 i/N）」段号；没有文档与链接形态。只推通知的通道（通用 Webhook、Telegram、邮件）不接报告。

限制：多个通道都能接收报告时只有第一个命中的生效；没有能接收报告的已启用通道时不出单漏洞稿（没有级别门槛可依），整项目报告照常生成但不推送；报告生成互斥，触发撞上占用时按 30 秒间隔等待生成器空闲（上限 10 分钟），耗尽才留 `attention_required`；**自动触发的报告运行走「暂停不取消」的登记通道**（与复核运行同一语义，只有删除/停机会停它）——完成报告是目标达成的交付物，不能被达成触发的自动暂停杀掉，手动报告照旧可被暂停取消；飞书卡片不经投递引擎（链接因通道而异）；推送失败按 1s/5s/30s 退避 3 次后放弃并留 `attention_required`。通道配置里的 `auto_report` 键已退役（生成开关移到项目，保存时丢弃该键）；`wiki_*` 键说明见上表。

节点健康没有后台周期探测：状态由态势页请求 `/api/fleet` 时按需探测（结果缓存 10 秒），所以节点异常事件也只在有人打开态势页时产生。

事件写入队列不做过滤；队列上限 1024，溢出时丢弃最旧的一条并累加 `dropped` 计数（页头与 `/api/notify/meta` 可见）。

## 通道

每条通道 = 连接参数 + 接收内容 + 投递模式 + 限流。

| 通道 | `kind` | 必填 | 可选 | 默认限流 | 正文上限 |
| --- | --- | --- | --- | --- | --- |
| 钉钉机器人 | `dingtalk` | `webhook` | `secret`（加签）；实现 `AutoReporter`，报告正文拆条直投 | 20 条/分 | 20000 字节 |
| 飞书机器人 | `feishu` | 机器人模式：`webhook`；应用模式（`mode: app`）：`app_id`、`app_secret` | `secret`、`receive_id`（留空发给自己=应用负责人，此时固定按 `open_id` 单聊）、`receive_id_type`（默认 `open_id`）；`wiki_space`（填了即作为自动报告的目的地，保存时校验）、`wiki_node`、`wiki_base_url`（均仅应用模式） | 100 条/分 | 卡片 24000 字节 |
| 企业微信机器人 | `wecom` | `webhook` | 实现 `AutoReporter`，报告正文拆条直投 | 20 条/分 | 4096 字节 |
| 通用 Webhook | `webhook` | `url` | `method`（默认 POST）、`content_type`、`headers`、`body_template` | 不限 | 不截断 |
| Telegram | `telegram` | `bot_token`、`chat_id` | `base_url` | 20 条/分 | 4096 字符 |
| 邮件 (SMTP) | `email` | `host`、`port`、`from`、`to` | `username`、`password`、`tls` | 60 条/分 | 不截断 |

- **接收内容**：`events` 是勾选的事件类型，空表示全部；`min_severity` 是最低级别门槛（`low`/`medium`/`high`/`critical`），只对携带级别的事件（`vuln_recorded`、`github_finding`）生效，无级别的事件不受门槛影响。`details` 选择事件附带的结构化字段，空表示全部（见[通知内容选择](#通知内容选择)）。过滤条件里没有项目范围字段。
- **投递模式**：`realtime` 即时逐条发送；`digest` 攒批，等该通道最老的待发记录满 `digest_minutes` 分钟后合成一条发出。
- **限流**：`rate_per_min` 大于 0 时，同一通道两次发送至少间隔 `1 分钟 / rate`。新建或更新时填 0 会被补成该通道的默认值；通用 Webhook 的默认值就是 0，即不限。

汇总消息按条打包，装不下的条目写进下一条；汇总开头带时间窗、总条数与级别分布，并在截断时说明其余条目随后送达。来自模型输出与被测目标响应的字段（标题、项目名、摘要）在各通道渲染前统一单行化并转义。

## 凭据掩码

每个通道声明两组键：凭据键（`secret_keys`）与目的地键（`destination_keys`），随通道列表下发。

- **回显**：凭据键的值替换为掩码值 `__masked__`（原值不超过 6 位）或 `__masked__:…` 加末 6 位。
- **更新**：掩码值原样回传表示保留已存值；显式空串表示清空该键；没有提到的键保持不变。
- **改目的地必须重新表态凭据**：改了目的地键（例如换了 webhook 地址）却没有对每个凭据键给出新值或显式留空，保存被 400 拒绝——防止只改地址就把真实凭据发往新端点。

## 投递引擎

引擎是实例生命周期内的单个 goroutine，每 3 秒一轮：先取出队事件、按通道勾选展开成投递记录，再按模式与限流发送。

- **状态机**：`pending → sent | failed`。`failed` 可以手动重试回 `pending`，`sent` 不可重试。
- **重试**：瞬时失败（网络错误、5xx、429、408 及各渠道的限流码）按 1 秒、5 秒、30 秒退避，第 3 次仍失败标 `failed`；永久失败（其余 4xx、配置非法）立即标 `failed`。
- **投递历史随项目落盘**：每次状态变化追加到 `<项目目录>/notify-deliveries.jsonl`（实例级事件落实例根的同名文件），读取时按投递 id 折叠取最新，封顶 500 条、显示最近 100 条。重启不清空；**项目删除**时随项目目录一起消失。队列、重试时刻表与限流时间戳仍在内存（当前进程的调度态）。
- **消息里的链接**：单条消息的「查看详情」回链由启动参数推导（`--agent-api-base`，缺省由 `--addr` 推导）；「在平台中查看全部」用 `notify.json` 的 `base_url`。

## 接口面

全部挂在实例面，只有操作员的控制台会话能调；harness 会话与复核凭据都到不了。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/notify/meta` | 总开关、回链地址、汇总周期、事件与通道类型枚举、事件字段目录、投递统计 |
| GET / POST | `/api/notify/channels` | 通道列表（掩码回显）/ 新建 |
| PUT / DELETE | `/api/notify/channels/{id}` | 更新 / 删除；类型不可改 |
| POST | `/api/notify/channels/{id}/test` | 用已保存的连接参数同步发一条测试消息；渠道原始错误以 502 透传 |
| GET | `/api/notify/deliveries?state=` | 投递历史，新到旧 |
| POST | `/api/notify/deliveries/{id}` | 把一条失败投递放回待发队列；记录不存在或不可重试时 404 |
| PUT | `/api/notify/settings` | 总开关、回链地址、汇总周期 |

更新通道时，`enabled` 与 `min_severity` 以请求里的值为准；名称、接收内容、投递模式留空表示保留。

## 出网守卫

通知由控制面进程直接发出，不经项目出口代理，也不读环境变量里的代理设置。

- **SSRF 防护在拨号阶段判定**，覆盖 DNS 重绑定：拒绝环回、链路本地（含 `169.254.169.254` 云元数据）、未指定地址与组播。RFC1918 私网放行——内网自建的消息服务与 SMTP 中继是合法用法。确实要投递到本机服务时，设置环境变量 `ZRECO_NOTIFY_ALLOW_LOCAL=1`。
- **拒绝跨主机重定向**：这些渠道的凭据就在 URL 里，跟随跳转等于把凭据交给重定向目标；同主机跳转允许，最多 5 次。
- **保存配置时校验 URL**：只接受 http/https，字面 IP 目标当场判内网拒绝，域名留给拨号阶段。
- **错误文本脱敏**：URL 压成 `scheme://host/…`，响应体只读 8 KiB、压成一行最多 200 字符；`last_error` 会进投递历史接口与日志，所以不带凭据。
- HTTP 整体超时 15 秒；邮件拨号 10 秒、会话 45 秒。

## 已知限制

- 16 种事件里只有 `vuln_recorded`、`github_finding`、`project_completed`、`node_unhealthy` 与 `model_fault_pause` 有触发点，其余 11 种可以勾选但不会产生通知。`model_fault_pause` 的载荷不带模型服务的原始错误文本；provider_fault 暂停本身仍不落盘到 manifest，重启后该项目回到「运行态未暂停」的初始判断。
- 通道不按项目过滤：一个通道要么收全部项目的漏洞入库，要么靠级别门槛筛。
- 控制台「重试」按钮调的是 `POST /api/notify/deliveries/{id}/retry`，服务端把 `/retry` 当成记录 id 的一部分，按代码当前返回 404；直接调 `POST /api/notify/deliveries/{id}` 可以重试。
- 投递历史重启即清空，事后排查只能看通道对端的记录。
