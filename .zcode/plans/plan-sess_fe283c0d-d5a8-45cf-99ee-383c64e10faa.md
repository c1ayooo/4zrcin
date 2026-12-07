# 飞书知识库自动报告 + 卡片推送

## Context

通知中心的飞书通道目前只能推 IM 卡片。用户要的完整链路：**达到漏洞级别门槛的漏洞 → 模型写单漏洞报告 → 写入飞书知识库（按项目分节点）→ 推送带链接的卡片给操作员**；**项目目标全部达成 → 自动生成整项目报告 → 同样入库推送**。通道配置页新增「自动报告」勾选、知识库名称与父节点，保存时校验应用是否有权限。版式借鉴 github.com/v-yun/vuln-report-skill（Step 式 PoC、证据引用纪律），不引入它的 docx/截图工具链。

前置事实：应用已验证有 docx 建删与协作者授权权限；wiki 空间列表为空——**用户需先把应用加进目标知识库空间**，否则保存配置时权限校验会失败（这正是预期行为）。

## 1. 新包 `internal/feishudoc`（wiki/docx 集成）

复用 `notify.FeishuTenantToken`（token 缓存）与 `notify` 包同款的出网守卫/错误脱敏模式；URL 基址走 `feishuAPIBase` 变量（已可测试注入）。

- `ResolveSpace(ctx, appID, secret, name)` — 按名称解析知识库 space_id（`GET /wiki/v2/spaces`，应用可见范围内）
- `EnsureProjectNode(ctx, cfg, project)` — 在父节点下按「项目名」找/建一级节点（`GET /wiki/v2/spaces/{id}/nodes` → `POST .../nodes`）
- `CreateDoc(ctx, cfg, project, title, markdown)` — 在项目节点下建 docx（`POST .../nodes` obj_type=docx），markdown→飞书 block 转换（仅标题/段落/列表/代码块/引用，够用即可），写 blocks（`POST /docx/v1/documents/{id}/blocks/children`），返回 wiki 链接（`https://{wiki域名}/wiki/{node_token}`；域名从 nodes 响应的 url 字段取，拿不到时用可选配置键 `wiki_base_url` 兜底）
- `GrantCollaborator(ctx, cfg, docToken, openID)` — 把操作员加为可编辑（已实测可行；操作员 open_id 缺省用应用负责人解析，已有 `feishuAppOwnerOpenID` 可移过来共用）
- `CheckAccess(ctx, cfg)` — 保存配置时的只读权限校验：解析 space、列父节点子节点；失败返回带原因的错误，API 层 400 拒绝保存
- 全部带 `feishu_app_test.go` 同款假服务测试（token/space/nodes/docx 端点覆盖）

## 2. 通道配置扩展（feishu 应用模式）

`internal/notify/feishu.go` + `cmd/zrcin/notify_api.go` + 前端字段表：

- 新键：`auto_report`（bool）、`wiki_space`（知识库名称）、`wiki_node`（父节点标题，空=根）、`wiki_base_url`（可选，链接域名兜底）
- `wiki_space` 加入 `DestinationKeys()`（它决定内容发往哪，改动应重新表态凭据）；`app_secret` 已在 `SecretKeys()`
- `Validate` 校验形状；**活体权限检查**放 API 层（`notify_api.go` validateChannel 之后）：`auto_report` 开且 kind=feishu 时调 `feishudoc.CheckAccess`，失败 400 带原因。`Channel.Validate` 接口签名不动
- 前端 `notify-fields.ts`：`mode=app` 且 `auto_report` 开时显示 `wiki_space`/`wiki_node`/`wiki_base_url`（复用本轮加的 `when` 机制）；`auto_report` 用 select 是/否（字段表现有类型最省改），`buildConfig` 转 bool（同 `tls` 的换算点）
- `Notifications.tsx` 弹窗自动获得新字段，无需改渲染逻辑

## 3. 单漏洞报告（模型生成）

- 新内置 skill `internal/skills/assets/zrcin-vuln-report/SKILL.md`：以现有 `zrcin-report` 的骨架（只写 `index.md`/`findings.json`、快照只读、证据不造假）+ v-yun 版式纪律（Step 式复现、每步带证据引用、锚定平台级别体系、不加营销式总评）
- `internal/report` 加单事实模式：`Generator` 增加可选 `FactFilter func(fact) bool`（或 `FactID`）；快照冻结只含目标漏洞 + 其证据副本，`BuildPrompt` 变体，`Validate` 复用（fact_exists/evidence_inside 子集），产物目录仍 `<CaseRoot>/reports/rp<id>/`，`Meta` 加 `vuln_ref` 标记单漏洞报告
- 报告运行照旧走辅助运行通道（不占指挥官/执行者槽位）

## 4. 触发点与推送编排（cmd/zrcin）

- **单漏洞**：`hub.go recordVuln` 在 `Emit(vuln_recorded)` 之后，遍历 notifyStore 启用的飞书通道：`auto_report` 开且 `notify.Match(通道Filter, snapshot)` 命中（门槛复用现有过滤逻辑）→ 对**第一个命中通道**启动单漏洞报告运行（避免多通道重复出稿）
- **目标达成**：新增通知事件 `project_completed`（`notify.go` 事件表 + 前端勾选项自动出现）；`Settled → AutoPause` 处（`hub.go:745`）Emit 该事件，并对 `auto_report` 通道启动整项目报告（现有 `Generator.Start`，不改动）
- **完成 → 入库 → 推卡片**：`report.Generator` 加 `OnReady func(Meta)` 回调；hub 侧注册：报告 ready 后调 `feishudoc.EnsureProjectNode → CreateDoc → GrantCollaborator`，成功后直接用该通道配置调 `notify.Get(KindFeishu).Send` 发卡片（`Item.DetailURL` = wiki 链接，绕过投递引擎——链接因通道而异，引擎快照不携带 URL）；推送失败按 1s/5s/30s 退避重试 3 次，仍失败写日志并在 `Delivery` 历史留一条 failed 记录（`Emit` 一个 `attention_required`，真实触发点 +1）

## 5. 文档

`docs/notify.md`（事件表、feishu 通道新键、已知限制更新）、`docs/01-architecture.md` §8（报告触发点补两句：自动报告与 wiki 推送）、README 不动。

## 明确不做

- 不引入 v-yun skill 的 docx 生成/截图工具链与验证门脚本；其版式纪律写进 SKILL.md 由模型执行
- 不做多通道同时出稿（首个命中通道生效）；不做 wiki 文档的更新/覆盖（同名漏洞重复触发直接复用已建节点下新文档）

## 验证

1. `go test ./internal/notify/ ./internal/feishudoc/ ./internal/report/ ./cmd/zrcin/ -count=1`（假飞书服务覆盖：space 解析、节点 ensure 幂等、md→blocks、协作授权、CheckAccess 拒绝路径）
2. 前端 `pnpm test web/tests/notify-fields.test.ts` + typecheck
3. 端到端（需你先在飞书把应用加进知识库空间，并授权重建+重启实例）：保存通道配置（权限校验过）→ 造一条达标漏洞 → 飞书收到单漏洞报告文档链接卡片，wiki 里出现在项目节点下 → 跑完一个项目目标 → 收到整项目报告卡片
