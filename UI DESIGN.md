# UI DESIGN.md

> **根据当前仓库反向整理**。本文档不是来自原始设计稿的官方规范，而是对 `web/` 前端现状（截至 2026-12 审计）的规则提取、冲突登记与判断依据。规则分四级标注：`[已确认]`（可直接用于新增代码）、`[合法变体]`（差异由场景决定）、`[历史冲突]`（同语义多实现，待裁决/迁移）、`[待确认]`（证据不足）。每条附仓库相对路径证据。与 `AGENTS.md` 冲突时以 `AGENTS.md` 为准；本文档只描述 UI 现状与判断依据，不涉及授权边界与审批机制。

---

## 1. 文档目的、适用范围与维护方式

- **目的**：为 `web/` 控制台（React 18 + Tailwind v4）的新增页面、组件与维护工作提供统一判断依据，覆盖颜色、字体、布局、组件、状态、响应式、动效与技术约束。
- **适用范围**：`web/src/**`（应用层）与 `web/packages/ui`、`web/packages/theme`（组件库/主题包）。不适用于 Go 控制面、harness 宿主与 `docs/` 文档。
- **维护方式**：
  - UI 行为变更合入时，同步更新本文档对应章节（新增/退役规则都要动）。
  - **只写当前实现**（对齐 AGENTS.md）：退役的组件、token 与规则从正文删除，不留历史描述；历史状态只保留在 §14 的冲突登记中，裁决完成后即移出。
  - 裁决一条 `[历史冲突]` 后，将其移入对应 `[已确认]` 章节，并在 §14 登记迁移完成情况。
  - `[已确认]` 规则必须持续附有效证据路径；证据所指代码被删除或重写时，规则降级为 `[待确认]`。每条规则都应能指出它防住的现状失败；指不出就不加，已有的删。
- **术语固定**（正文、代码与沟通按这套词，不另造说法）：
  - rail = `ConsoleRail`（左侧导航栏）；页头 = `Page` 的 header；面板 = `Panel`；弹窗 = `Dialog`；抽屉 = `Sheet`（侧滑形态）；浮层 = `Popover` / `DropdownMenu` 一类非模态层。
  - 语义色 = success / warning / caution / info / review / ai / stopped 七色；ink = `--ink-1/2/3` 三级文本色；token 真值 = `web/src/app.css` 的 `:root` / `.dark` / `@theme inline`。
- **本次审计范围**：
  - 全量通读：`web/src/app.css`、`web/packages/theme/src/*`、`web/packages/ui/src/*`（34 个组件文件）、`web/src/main.tsx`、`web/src/App.tsx`、`web/index.html`、`web/prototype/console.html`。
  - 重点审计：外壳与骨架（`GlobalShell.tsx`、`GraphView.tsx`、`ConsoleRail.tsx`、`SideNav.tsx`、`Page.tsx`、`PageSkeleton.tsx`、`TabBar.tsx`）、代表页面（`Overview.tsx`、`Projects.tsx`、`Runs.tsx`、`Settings.tsx`、`Messages.tsx`、`Access.tsx`）、图谱画布（`src/graph/*`、`components/graph/*`）、弹窗组件、`lib/access.ts`、`lib/navigation.ts`。
  - 统计性扫描：断点/容器查询、硬编码颜色、arbitrary values、z-index、动效类、弹窗实现。
  - **未覆盖**：`views/` 其余页面（Fleet、Knowledge、Vulns、Rules、Notifications、Evidence、Traffic、Assets、Reports、Decisions、Memory、Nodes、Terminal、Toolbox、Workers 等）仅做了加载/空态与硬编码的模式级扫描，未逐页通读；`web/tests/` 未审；Go 端渲染的模板（若有）未审。

## 2. 产品界面特征与设计优先级

- `web/src/app.css:18-37` 明文定义产品气质与预算，以下为可直接执行的结构性结论：
  - `[已确认]` 控制台是**安全运营面板（security operations surface）**：深色主题是产品默认脸面，浅色主题是可切换的备用主题（`app.css:18`；`web/packages/theme/src/ThemeProvider.tsx:11` 默认 `'dark'`；`web/index.html` 根元素固定 `class="dark"`）。
  - `[已确认]` **60-30-10 颜色预算**：60% 画布 `--background`，30% 容器/surface + 细线，10% 品牌强调色 `--primary`（CTA、激活标记与字标）。大屏的另两色以 `--signal-attention`（热/此刻）与 `--signal-live`（在线/已接入）登记，只用在有该语义的小面积位置，不做装饰色（`app.css:23-27`）。
  - `[已确认]` **语义色是判定结果，不是装饰**：success/warning/caution/info/review/ai/stopped 只以小面积 tint（约 /10~/12 底）+ 1px 同色边框出现，不做大面积填充（`app.css:27-32`）。
  - `[已确认]` **信息密度优先于留白**：全站正文基准 15px、控件高度 32/28px（大屏 34/30，超宽 36/32）；侧栏换视图时只有新挂载的工作区做 140ms opacity 入场，不为高密度实时阅读增加位移、缩放或等待（`app.css` 的 `--zrcin-control*`）；尺寸与间距按 FORGE 大屏的 1920×1080 画布折算，不为普通页面另开一套尺度。
  - `[已确认]` **层级来自 ink + 字重 + 字号，不靠单一灰**（`app.css:34-36`）；卡片分离靠 tint + hairline 边框，不靠堆叠阴影（`app.css:99-103`）。

## 3. 已确认的设计原则、非目标和禁止项

- `[已确认]` **动效预算（2026-12-11 登记克制反馈）**：页面 body、panel、行、卡片、通知原地出现，不做入场淡入/错峰上浮/扫描线/呼吸光晕。保留的动效只有：进行中状态反馈、图谱画布自身动效、侧栏切换视图时新挂载工作区的 140ms opacity 入场（`.zrcin-view-enter`；`@starting-style` 触发，无 keyframe、不改几何、骨架不参与、reduced-motion 关闭），以及三项由用户诉求转译来的状态反馈——`TabBar` 测量胶囊 160ms 位移/宽度、图表卡 hover 140ms 表面收敛、原位放大后的底部缩略条颜色过渡。它们都不是入场，不新增 keyframe；reduced-motion 下位移停下、颜色反馈保留（`app.css` 的 `.zrcin-tab-glide/.zrcin-card-touch`、`TabBar.tsx`、`OverviewInsights.tsx`）。
- `[已确认]` **导航提交瞬时**：不使用 View Transitions，页面切换仍是同步 `navigate()`；视觉入场只发生在新页面挂载后，不把快照/等待插进点击路径（`web/src/lib/navigation.ts:10-33`）。
- `[已确认]` **窗口本身永不滚动**：`html/body/#root` 为 `overflow:hidden` + `overscroll-behavior:none`，滚动区域全部在页面/面板内部，且增长型滚动区用 `.zrcin-scroll`（stable gutter + contain）（`app.css:267-293`、`app.css:552-561`）。纯横向表格容器不加 `.zrcin-scroll`：`overflow-x:auto` 会让 `overflow-y` 计算值也变成 `auto`，叠加 `contain` 后鼠标滚轮停在表格上被内层容器吞掉，页面纵向滚动失效。
- `[已确认]` **键盘可见环全局统一**：`focus-visible` 走 `app.css:305-308` 的全局 outline（2px、ring 色 70% 透明、offset 2px）；组件内不需要重复写 outline，只有当组件改用 Radix ring 写法时才自管（现状见 §14 冲突 6）。
- `[已确认]` **文字最小 12px**：正文不低于 13px；12px 仅用于 mono meta（ID、计数）与 badge；任何渲染不得小于 12px（`app.css` 的 `@theme inline` 字号 ramp）。现状违规登记见 §14 冲突 4。
- `[已确认]` **非目标**：不做营销页/插画体系；不引入第二套图标库；不做路由库（URL 即状态，见 §12）；不做页面级权限门（见 §8.5）。
- `[已确认]` **禁止项**（可搜索验证）：
  - 禁止在 TSX 中写 hex/rgb 颜色字面量——唯一合法位置是画布/终端的颜色兜底（§11.4）。
  - 禁止新增入场动画 keyframe 到 `app.css`；禁止裸 `animate-*`（必须 `motion-safe:` 前缀）。
  - 禁止绕过 `@cyber/ui` 自写弹窗/菜单原语（现状零违例，见 §7.4）。
  - 禁止为单个页面新增语义重复的颜色/间距/圆角值。

## 4. 页面骨架、内容容器与信息层级

### 4.1 应用外壳

- `[已确认]` 无路由库，URL 是唯一状态源：`/p/<id>/` 进项目壳（`GraphView`），否则 `/g/` 进全局壳（`GlobalShell`）；视图切换 = `?view=` / `?tab=` 参数，导航走 `history.pushState` + 自定义事件 `zrcin:navigate`，React 用 `useSyncExternalStore` 订阅（`web/src/App.tsx:60-68`；`web/src/lib/navigation.ts:28-33`；`web/src/lib/hooks.ts:16-19`；`web/src/lib/api.ts:220-223`）。
- `[已确认]` 两个外壳同构：根容器 `flex h-full w-full flex-col gap-3 overflow-hidden p-3 lg:flex-row`（先给四周 12px，侧栏与内容列都不贴屏幕边），左侧 `ConsoleRail`，右侧内容列（`web/src/views/GlobalShell.tsx`；`web/src/views/GraphView.tsx`）。
- `[已确认]` `ConsoleRail` 三形态（`web/src/components/ConsoleRail.tsx`）：
  - 桌面 `≥1024px`：`<aside>` 是浮置卡片——`rounded-xl border border-hairline shadow-soft` + `overflow-hidden`，宽 216px、`xl` 起 228px；可收起为 56px 图标条（品牌字标、组标题、项目切换与页脚隐藏，`SideNav` 退化为居中图标、label 转 title 提示），偏好存 `localStorage['zrcin-rail-collapsed']`，两个壳共享；
  - 移动 `<1024px`：顶栏也是浮置圆角卡片，与页头、内容卡片共用外壳 `p-3` 的同一条边（自己不写 `mx`），高度与页头一致（`pageHeaderMinHeight`），加 `Sheet side="left"` 抽屉（宽 280px，最大 85vw），点击导航项/视图变宽自动关闭，抽屉不提供收缩形态。
  - rail 内容自上而下：Brand（84px 宽）→ 收起开关 → 标题 → context（项目壳）→ 导航项 → footer（`mt-auto`，收起时隐藏）。品牌行直接复用 `pageHeaderMinHeight`，与工作区页头同高、同一条顶边（基础 61px、≥1440px 63px、≥2200px 65px）。
- `[已确认]` 全局壳侧栏底部的「进入项目」指向**最近有运行活动**的项目：实例快照 `api.fleet` 里正在跑的 run 优先，其次最近一次 run 的结束（或开始）时间；快照没到时退回项目索引第一个，按钮不藏也不闪（`web/src/lib/project-activity.ts`、`web/tests/project-activity.test.ts`）。项目列表页里的「打开项目」仍是各行自己的按钮，不走这个 shortcut。
- `[已确认]` 全局壳导航是扁平 7 项（态势/项目/知识/漏洞库/情报/应用目录/设置，`GlobalShell.tsx`；通知中心并入应用目录，旧 `?view=notifications` 落到该页通知 tab）；「知识」页内两 tab（世界知识/规则库，`views/KnowledgeHub.tsx`，旧 `?view=rules` 落到规则 tab）；侧栏条目只写「情报」，页内标题仍写「GitHub 情报」（`views/GitHub.tsx`），指同一页；GitHub 情报页在全局壳内另有三 tab（情报/规则/设置，`?tab=` 驱动，默认情报，`views/GitHub.tsx`、`GlobalShell.tsx`）；应用目录页内四 tab（MCP/技能/工具/消息，`?tab=` 驱动，默认工具，`views/Applications.tsx`）；没有全局资产库页——资产库是项目所属的（`docs/assets.md`）。资产是项目壳的一级页（`?view=assets`，`views/AssetsGraph.tsx`：力导向关系图谱 + 右侧资产清单 + 来源类型分布，旧书签 `?view=evidence&tab=assets` 归一到这里）；查询语言搜索、覆盖三态 Chip、单位面板与详情抽屉的库操作沿用 `views/Assets.tsx` 的 `asset-library` 契约。项目壳导航 11 项分 3 段（不写组标题，段间一条 hairline，`GraphView.tsx` 的 NAV 与 NAV_GROUPS）：概览/图谱/会话/项目文档/资产/证据/战场知识/报告/决策/执行环境/项目设置；运行态势（2026-12-09 的项目级大屏，§5.5、§11.3）自 2026-12-12 起是概览页内的第二个 tab（`?view=overview&tab=situation`，旧 `?view=situation` 由别名归一到这里），不占侧栏，项目页头的「更多」里保留跳转条目；应用目录 2026-12-12 从项目壳迁到全局壳 `/g/?view=apps`，旧书签由 `GraphView.tsx` 整页跳到全局壳（§6）。会话页并入会话对话面（`web/src/console/ConsoleView.tsx`）；4 个合并页通过 `?tab=` 二级切换：项目文档 2 tab（文档/访问与交接，`views/DocsHub.tsx`，旧 `?view=access` 落到访问 tab）、证据 4 tab（证据/事实/流量/漏洞，`views/EvidenceHub.tsx`，旧 `?view=vulns` 落到漏洞 tab）、执行环境 7 tab（执行器/会话/终端/REPL/工具调用/扫描作业/隧道，`views/ExecutionEnv.tsx`，旧 `?view=executors` 与 `?view=nodes` 都落到执行器 tab，旧 `?view=toolbox` 与 `?tab=toolbox` 整页跳到应用目录工具 tab；机器只叫执行器，「节点」只指图谱拓扑；隧道 tab 是只读拓扑，展示控制面→引擎→中继→发布端口→节点的代理关系，`views/Tunnel.tsx`）、决策 3 tab（决策/待你处理/记忆）。战场知识页另有页内两级 tab（打法知识/经验库，`views/Playbooks.tsx:71,217-228`）。
- `[已确认]` 页级 tab 条一律由 `Page` 渲染在页头正下方、滚动体之外（`Page.tsx` 的 `tabs` / `PageTabsContext`，`data-testid="page-tabs"`）；GitHub 情报、全局设置、应用目录、执行环境、决策、证据、概览七处页级 tab 都走这条路径，长列表滚动时 tab 不动。表单/面板内的 Radix `Tabs` 与 `TabsList` 仍留在内容里，不算页级 tab。
- `[已确认]` 项目壳的「项目设置」页只呈现当前项目，按「起飞前检查」的顺序排：项目概览（名称、围栏与目标状态徽标、范围、简报、三项派发参数）→ 任务定义摘要（起点/目标/约束，只读，目标行带状态）→ 围栏编辑器与出口代理 → 派发默认值；不列实例全部项目，也不读 `?project=`。跨项目切换由外壳的项目选择器负责。页头不再用 meta 重复项目名（外壳选择器、面包屑与概览都已指明）；概览指标只留派发参数三项（生效并发/单轮时限/创建日期，`@sm` 起一行三列），账本计数在页头条、不重复，「执行中」只由标题徽标表达；围栏与目标的状态句先于任何计数，因为这一页先回答「能不能继续跑」（`views/ProjectSettings.tsx`、`tests/project-settings-view.test.ts`）。
- `[已确认]` 页面 chunk 一律 `lazy` 加载，`Suspense` fallback 为 `PageSkeleton`，hover/focus 预取（`GlobalShell.tsx:43-66,120-163`）。

### 4.2 Page 契约

- `[已确认]` 所有页面头部走 `Page` 组件（`web/src/components/Page.tsx:57-175`）：
  - 提供 全站唯一 `<main id="zrcin-main" tabIndex={-1}>` landmark，skip link 指向它（`main.tsx:37-57`；`ConsoleRail.tsx:8-14`）。
  - 头部一行：eyebrow（11px，项目名或「全局控制台」）+ `/` + `<h1>`（20px/600，2200px+ 24px）+ status；右侧账本计数 → meta → controls → actions → 主题菜单 → 登出。**页头高度全站唯一**：唯一来源 `pageHeaderMinHeight = min-h-[calc(var(--zrcin-control-sm,32px)+29px)]`（`Page.tsx:38`，即 control-sm 内容行 + 上下 14px 内边距 + 1px 高度余量：基础 61px、≥1440px 63px、≥2200px 65px），内容行垂直居中，不随内容变高。**页头是浮置卡片**：`rounded-xl` + `ring-1 ring-hairline` + `shadow-soft`，**不写左右外边距**——页边只有外壳根容器的 `p-3`（四周 12px）与 `gap-3`（侧栏与内容列之间 12px），页头外沿、内容卡片与会话页工作面落在同一条线上；`ring` 是阴影不占布局高度；顶部留白同样来自 `p-3`，页头自己不加 `mt`。卡片内 `px-4`，标题与卡片正文落在同一条内边线。**≥1024px（lg，桌面 rail 布局）页头永远一行**：header 从 lg 起 `flex-nowrap`，账本计数、meta、actions 是 header 的直接子项（不嵌套右列——嵌套层的 min-content 会让 flexbox 对「谁还能让」说谎），让位顺序就是兄弟收缩权重，由 flexbox 直接执行：① 页面 meta 从 lg 起常驻行上且不换行——没有任何「到某个宽度才出现」的开关，放得下完整显示，放不下最先让光（`shrink-10`、下限为零），有多少余量显示多少，逐项截断出省略号、完整文字进 title（`Page` 把每个 meta 项包进 `min-w-0 truncate` 的壳并从节点取纯文本作 title，fragment 逐层拆开到叶子）；② 账本计数（`BoardCounters`）xl 以下自折进下拉、只留「在跑 N」——xl 以下含 1024px 以下的移动布局都折叠，下拉面板锚在触发器右侧（窄视口下触发器贴近行尾，左锚会把 240px 面板伸出屏幕）；两态都 `shrink-0`，只在断点处切换，不被逐像素压扁；③ eyebrow 项目名在 meta 让光后收缩（名字列 `shrink-1`、下限为网格 min-content），全名进 title；④ 「指挥官请求停止」等宽徽章截断，全文在 title。标题与状态徽章永不收缩：标题组在 lg 是一张网格（`grid-cols-[minmax(0,auto)_auto_max-content_max-content]`，第四轨是外壳小标的固定槽位——第四个没有显式轨道的子项会掉到隐式第二行、把页头撑高）——eyebrow 轨道 `minmax(0,auto)` 对列下限贡献为零，标题轨道 `auto`、状态与外壳小标轨道 `max-content`（CJK 的 min-content 是单字，`auto` 会把「运行中」挤成竖排），名字列的下限因此精确等于「斜线+标题+状态」；h1 `lg:whitespace-nowrap`，controls/actions 组 `shrink-0` 且不带 `min-w-0`（组的 min-content 就是按钮全宽，是诚实的收缩终点）。<1024px 的移动布局（顶栏 + 抽屉）仍允许整行换行（meta 行在移动端跟随基线换行显示），是换行撑高的唯一合法场景。`Page` 没有 `subtitle` / `headerClassName`——副标题一律删除（数据迁 `meta`、说明直接删），页头也不能被单独压矮。回归测试 `web/tests/page-header.test.ts`。
  - 标题组末位是外壳注入的小标槽位（`data-testid="global-header-badge"`，`GlobalChromeContext`，`Page.tsx:271-273`）：先常显当前构建——全局壳读一次 `api.version`，以 mono/meta、ink-3 写出 `v0.1.0`（`data-testid="global-version"`，title 带提交短号、构建时间与工作树脏标记，读取失败静默不占位）；更新状态追加在其后——按 5 分钟轮询 `api.updateCheck`，只在 `update_available` 时给 warning 按钮「有新版本」、在已下载并校验后给 info 按钮「待重启」，两者都跳到 `/g/?view=settings&tab=update`；检查失败、`dev` 构建与「已是最新」都不出更新标，页头不报错。
  - 项目壳页头只把常用状态控制直出（暂停/继续、LLM 账号切换、图谱页的「新建意图」）；其余动作一律进**常驻的「更多」**弹层：收口项目并完成目标、追加目标并继续（仅暂停且已收口/完成后出现）、运行态势与项目设置的跳转（`views/GraphView.tsx` 的 `moreActions`）。触发按钮不随动作数量或暂停状态变化，只在清单为空时才不渲染，因此相邻按钮不会因状态切换位移。**「跑一轮」已删除**：它只发 `Wake("operator")` 强制一个账本没变化的模型回合（`internal/api/api.go` 的 `triggerDecide`、`internal/decider/runner.go` 的 `isForced`），而决策循环本来就会在账本变化、心跳、重试、截止时间与重启/继续时唤醒；没有新输入的强制轮只会空烧一次模型调用（`tests/project-chrome-actions.test.ts`）。
  - `scroll` 默认 `true`：Page body 承担滚动并按 URL 记忆阅读位置（`useScrollMemory`，`web/src/lib/view-memory.ts:85-98`）；`scroll={false}` 时页面自管滚动（现状使用者：Overview、Runs、Messages、GraphPanel 等，见 `views/*.tsx`）。
  - `chrome.error`（项目级错误）渲染在 header 下方，destructive Callout（`Page.tsx:155-159`）。
- `[已确认]` **页面上下留白统一**：外壳 `p-3` 给四周 12px，Page body 只补 `pt-3`（页头与内容之间 12px），页面与页头都不再自加横向内边距；正文卡片、页头、骨架都落在同一条 12px 边上（`web/tests/page-header.test.ts`）。
- `[已确认]` `Panel` 是唯一卡片配方：`section.zrcin-panel`（card 底 + hairline 边 + 1px 阴影）+ 可选 `zrcin-panel-header`（surface-2 42% 混色条）+ `p-4` body（`Page.tsx:186-210`；`app.css:379-394`）。
- `[已确认]` 设置页多面板 tab 用显式列容器承载同列面板（当前「工具与扩展」「运行与围栏」）：列内纵向堆叠，不让 CSS Grid 行高把短面板顶到行首形成空档（`views/Settings.tsx` 的 `SettingsColumn`、`tests/fa1-settings-ui.test.ts`）。
- `[已确认]` **设置 → 版本与更新（2026-12-12）**：设置页第 5 个 tab（`?tab=update`，`RadioTower` 图标，排在账号之前），两段「当前构建」「上游最新发布」加「检查更新」「下载并校验」两键。状态徽标只写读取中／未知／检查失败／已是最新／有新版本／已校验·待部署；失败原因原文进 destructive Callout，成功只承诺下载与校验完成，替换与重启写「由部署流程执行」。面板自持 5 分钟轮询，与页头小标读同一接口但不共用状态（`views/Settings.tsx` 的 `UpdatePanel`、`lib/api.ts` 的 `updateCheck`/`updatePrepare`、`tests/update-ui.test.ts`）。
- `[合法变体]` **页面最大宽度逐页设定**（信息密度不同）：Overview 1680px、Projects/Fleet 1440px、Messages 96rem、Settings 104rem；项目壳的内容页（项目文档、规则库、访问与交接等）不设居中限宽，直接用 `Page` 的左右边，内容与页头标题同一条左边缘（`views/Overview.tsx:200-237`、`views/Projects.tsx:208-298`、`views/Settings.tsx:60-101` 等）。全高工作面（会话页）同样落在这一条边上，两栏包进一张 `rounded-xl border border-hairline bg-card shadow-soft` 的卡片，卡片外沿与页头外沿重合（`web/tests/console-layout.test.ts`）。新页面按内容密度自选一个相近值，不必对齐到单一数字；确需限宽时用左对齐的 `max-w`，不写 `mx-auto` 居中缩进。

### 4.3 信息层级（文字角色）

- `[已确认]` 文字角色由 `app.css:507-531` 的工具类承担：`.zrcin-eyebrow`（12px/500/0.08em/ink-3）、`.zrcin-section-title`（15px/600/ink-1）、`.zrcin-stat`（mono 30px/600）。`.zrcin-subtitle` 已随页头副标题一起删除，无替代类。
- `[已确认]` 数字列必须用 `.zrcin-nums`（tabular-nums），mono 场景用 `.zrcin-mono`（`app.css:488-497`）。
- `[已确认]` 长证据名/工具输出必须 `.zrcin-break`（overflow-wrap anywhere），不得撑宽布局（`app.css:539-543`）。

## 5. 颜色、字体、间距、尺寸、圆角、边框、阴影 Token

### 5.1 Token 唯一真值

- `[已确认]` **`web/src/app.css` 的 `:root` / `.dark` + `@theme inline` 是唯一生效的 token 真值**。`@cyber/theme` 包内另有三代未生效的调色板（见 §14 冲突 1），`web/prototype/console.html:6-37` 的 token 与 app.css 保持一致，佐证 app.css 权威地位。
- `[已确认]` Tailwind v4 语义类直接可用：`bg-background`、`bg-surface-1/2/3`、`bg-card`、`bg-popover`、`text-ink`、`text-ink-2`、`text-ink-3`、`text-primary`、`bg-primary-solid`、`bg-destructive`、`border-border`、`border-hairline`、`border-input`、`text-success/warning/caution/info/review/ai/stopped` 等（`app.css:152-197`）。

### 5.2 颜色

- `[已确认]` 品牌色（冰蓝，与大屏 `#9cd0ff` 同色）：
  - 深色：accent ink / 2px 标记 / focus ring 用 `--primary: #9cd0ff`；CTA 实心 `--primary-solid: #9cd0ff`（冰蓝底 + 深墨字 `--primary-foreground: #04121d`，AA 11.5:1）、hover `#b8ddff`（`app.css` 的 `.dark` 块）。
  - 浅色：`--primary: #0e7490`，solid/hover `#0e7490`/`#0a5e73`（白字 AA 5.4:1）。
  - 质量底线由测试锁定（`web/tests/fa3-app-css.test.ts`）：正文色对画布 ≥4.5:1、CTA 底字 ≥4.5:1、语义色与主色色相距 ≥30°、destructive 与 primary 不得同值。
- `[已确认]` **执行者标识色 `--actor-1..8`**（mint/冰蓝/琥珀/粉/青/薰衣草/黄绿/珊瑚，与大屏的八条轨道同色，两套主题各一档，`@theme inline` 注册为 `text-actor-N`/`bg-actor-N`）：只用于「是谁」的身份编码（运行态势页按意图 ID 稳定取色），不用来表达判定；语义色与主色不受它们影响。
- `[已确认]` 文本只用四级 ink：`--ink-1`（主文）、`--ink-2`（次文）、`--ink-3`（caption/eyebrow/占位）、`--ink-disabled` 场景由 opacity 表达（`app.css` 两套主题各一组）。
- `[已确认]` **暗色是深空画布（与大屏同源）**：`--background: #05070a`、`--card: #080b10`（与 FORGE `--panel` 同色）、`--popover: #0b1118`；surface 阶梯 `#070a0f / #0c1118 / #141b24`（首档即 FORGE panel 叠在画布上的实际底色）；border `#1a2331`、hairline `#111823`；ink 阶梯 `#d8e0ea / #97a3b2 / #6f7b8a`（对画布 15.2 / 7.9 / 4.7:1）。大屏 `--card` 的 `rgba(5,7,10,.74)` 是面板内嵌块，对应控制台的 `--surface-1`，不拿来做浮层卡片底色。
- `[已确认]` **亮色是冷白纸面**：`--background: #f2f5f9`、`--card: #ffffff`、`--popover: #ffffff`；surface 阶梯 `#e9eef4 / #f6f9fc / #dde6ef`；border 阶梯 `#d3dce5 / #e4eaf1 / #bcc9d6`；ink 阶梯 `#101822 / #46525f / #5c6875`。所有中性色带一点冷蓝，与暗色的冷画布同一气质；`ink-3` 在冷白上 5.2:1，12px meta 也达 AA。
- `[已确认]` **主题入口只有一个，内含两个轴**：`Page` 页头右侧的 `ThemeMenu`（`data-testid="theme-toggle"`，调色板图标），浮层里是明/暗两键与十套系列。`ThemeProvider`（`@cyber/theme`）持有 `theme`（`aspect-theme`，默认 `dark`）与 `series`（`aspect-series`，默认 `forge`），切换时同步 `<html class="dark">`、`data-series` 与 `color-scheme`。`web/index.html` 在首帧前读同一组键：保存为 `light` 时先移除 `.dark`，保存的系列先写到 `dataset.series`，避免闪帧；`theme-color` 为暗 `#05070a` / 亮 `#f2f5f9` 两档。回归测试 `web/tests/theme-toggle.test.ts`。
- `[已确认]` **系列是强调色身份，不是第二套底色**：十套系列来自大屏原型（OPS 纸面工程、SPIDER 蛛网战术、NEURAL 神经星环、FACTORY 机器人工厂、NEBULA 星核蜘蛛、FORGE 视界熔炉、WORKS 天工开物、ION 离子回路、PARK 智造园区、HQ 智能总部），每套只覆盖 `--primary` / `--primary-solid` / `--primary-solid-hover` / `--ring` 与菜单色块 `--series-swatch`。明暗两套值在 `app.css` 各自成对（`[data-series=…]` 与 `html.dark[data-series=…]`），因此明暗与系列可任意组合；`forge` 重复基础冰蓝，是默认值。系列不改语义色、`--signal-live` / `--signal-attention` 与 ink 阶梯。
- `[已确认]` **浮置卡片一律纯色、无装饰渐变**：页头、Panel、会话工作面、项目卡、指标卡与底部 Dock 都用 `var(--card)`，侧栏品牌区也不再带 radial wash；渐变只允许出现在网格线、进度条与图例色带这类功能位置。Dock 是 `var(--radius-lg)` 的实色柔角条，只用 hairline/border 与 `--shadow-soft`，不做 `backdrop-filter`、环境光斑或胶囊圆角（`app.css` 的 `.zrcin-action-dock`、`web/tests/fa3-app-css.test.ts`）。回归测试 `web/tests/page-header.test.ts`。
- `[已确认]` 语义色集合：success / warning / caution / info / review / ai / stopped。`review`（薰衣草 `#b3a2ff`/`#5a55d6`）= 独立复核进行中；`info`（蓝紫 `#8580ff`/`#2242d4`）与 `ai`（`#d4a6ff`/`#6b3fc0`）随冰蓝主色一起落在 ≥30° 之外；`stopped`（rose）= 显式停止，不是失败（`app.css` 两套主题块）。派生半透明一律 `color-mix(in oklab, <token> N%, transparent)`。日历热力图的严重度另有独立红阶 `--sev-low/-medium/-high/-critical`：同一红色相，等级越高越红，明暗各一套；它只表达格子的深浅，不占用语义判定色。
- `[已确认]` 画布状态色映射：意图 running/pending/waiting/done/parked/stopped 与事实类型（vuln/cred/host/service/loot/artifact/note）各有独立色，另带 `actors`（--actor-1..8 的画布兜底，`web/src/graph/palette.ts`）。
- `[合法变体]` 选中态高亮四种形态按控件语义区分：导航当前页 = `aria-current` + 左侧 3px primary 条（`app.css:360-372`）；列表行选中 = `bg-primary/[0.09]` + 左侧 inset 2px primary（`web/packages/ui/src/list-row.tsx:28`）；tab 选中 = `bg-surface-3` + `shadow-soft`，**不用强调色**以保持 CTA 唯一强调（`web/src/components/TabBar.tsx`）；底部 Dock 当前页 = `aria-current` + `bg-surface-3` + 2px inset primary（`ProjectDock.tsx` 的 `.zrcin-dock-active`），它是快捷动作，不替代 rail 的整树导航。四类不可互换。

### 5.3 字体

- `[已确认]` 字体族：全站与运行态势大屏同一套——sans = `"JetBrains Mono", "Noto Sans SC Variable", "Noto Sans SC", "PingFang SC", "Microsoft YaHei", system-ui…`；mono = `"JetBrains Mono", "Noto Sans SC Variable", "Noto Sans SC", "PingFang SC", ui-monospace…`。三套字面全部前端打包（OFL 许可，`app.css` 顶部 @import）：JetBrains Mono latin 400/500/700/800（各 woff2 约 24KB）负责拉丁与数字；**Noto Sans SC Variable 负责中文**，`font-weight: 100 900` 变体轴按 unicode-range 切成 97 片（每片 20–90KB，浏览器只取当前页面用到的字），标题的 600 是真实半粗而不是 700 回退；Syncopate latin 400/700 是大屏显示字。中文必须走打包的这一族：此前只有态势页的运行时 webfont 带完整字重轴，其余页面用系统静态 `Noto Sans SC`，同一句话在两处字重与字宽都不同；现在所有页面与大屏同名同轴。态势页也不再运行时拉 `fonts.googleapis.com`，离线与内网都保持同一字形。回归测试 `web/tests/fa3-app-css.test.ts` 锁定两处首族、打包清单与「无远端字体」。
- `[已确认]` 字号 ramp（`app.css:209-235`）：

  | 角色 | Token | 值/行高 | 用途 |
  |---|---|---|---|
  | eyebrow | `text-eyebrow` / `.zrcin-eyebrow` | 12/17, 0.08em | 眉题、meta（带字距的大写眉题） |
  | meta | `text-meta` | 12/17, 无字距 | 12px 标签与 meta 的默认档（eyebrow 去字距/去大写的孪生档） |
  | caption | `text-caption` | 13/19 | 说明行 |
  | ui | `text-ui` | 14/21 | 控件文字 |
  | body | `text-body`（body 基准 15px） | 15/23 | 正文 |
  | h4 | `text-h4` | 16/24 | 强调正文 |
  | h3 | `text-h3` | 18/26 | 弹窗标题 |
  | h2 | `text-h2` | 22/30 | 页面标题 |
  | h1 | `text-h1` | 26/34 | 大标题（2200px+ 页头） |
  | stat | `text-stat` | 30/1.1 | 指标值 |

- `[已确认]` **字号档位政策（2026-12-07）**：新代码零裸像素——字号只用上表档位类；**Tailwind 默认字号刻度已关闭**（`app.css` 的 `@theme inline` 开头 `--text-*: initial;`，`text-xs/sm/base/…` 类不再生成，自定义档不受影响），字号只出自上表；组件库（`packages/ui`、`packages/theme`）不允许任何 `text-[…]px`（源码级契约测试锁定）；应用层存量的 `text-[11px]/text-[12px]/text-[13px]`（约 960 处）暂不迁移、**只能减不能增**，按文件的基线记录在 `web/tests/ui-conventions.test.ts`，迁移或删除后把基线数字调小。存量迁移与取舍由操作员裁决，另有工单。

- `[已确认]` 存量裸 px 与档位并存的现状数字（2026-12-07 归档后）：`text-[11px]` 630 处、`text-[12px]` 302 处、`text-[13px]` 47 处，档位外与半像素已清零；新代码零裸像素、存量只能减（本节上方政策条）。

### 5.4 尺寸、圆角、边框、阴影、层级

- `[已确认]` 控件尺度 token（2026-12-10 与 FORGE 大屏对齐）：`--zrcin-control` 默认 32px，≥1440px 34px，≥2200px 36px；`--zrcin-control-sm` 28/30/32px。横向内边距 `--zrcin-control-pad: 12px` / `--zrcin-control-pad-sm: 8px`，Button `default/sm/lg`、Input、SelectTrigger 读它们，不再写 `px-3.5/px-3/px-2.5`。**全部**基础控件仍读高度 token：Button `default/sm/icon/icon-sm` 与 `xs/lg/icon-xs`（后者为 `calc(var(--zrcin-control) ± Npx)`，`button.tsx`）、Input/Select/TabsList（`input.tsx`、`select.tsx`、`tabs.tsx`）。禁止再引入硬编码控件高度。唯一的页面级 token 覆盖是态势页工具条：`.zrcin-dashboard-toolbar` 把两个 token 都置为 32px，控件本身仍读 token（§5.5）。
- `[已确认]` 圆角（统一柔角细线语言，2026-12-11 起）：`--radius: 6px`；`rounded-sm`=4、`rounded-md`=6、`rounded-lg`=8、`rounded-xl`=10。面板、卡片、页头与指标卡都读这一组令牌（`.zrcin-metric-cards > *` 用 `var(--radius-md)`），1px hairline 仍是分界，不再靠投影堆叠；图谱覆盖卡片用 `var(--radius-sm)`，FORGE 态势页自身的 `forge.css` 是该页登记例外。`rounded-full` 仅用于 Chip/圆点/滚动条。
- `[已确认]` 边框三档：`--border`（强）、`--hairline`（弱，卡片与浮层默认）、`--input`（表单控件描边）（`app.css:70-72`）。浮层（Dialog/Sheet/Dropdown/Popover/Tabs 容器）一律 `border-hairline`；菜单分隔线统一 `bg-hairline`（`dropdown-menu.tsx`、`select.tsx` 的 Separator）。
- `[已确认]` 阴影三档 token：`--shadow-soft`（卡片）、`--shadow-lifted`（tooltip）、`--shadow-elevated`（弹窗/浮层）（`app.css:236-238`）。卡片层级靠 tint + hairline，不靠阴影堆叠。列表行选中标记统一用 `.zrcin-selected`（2px inset 品牌色）与 `.zrcin-selected-info`（info 版）工具类，不再手写 `shadow-[inset_2px_0_0_var(--primary)]`（`app.css` utilities 层；`list-row.tsx:28` 与全部手写选中行已换用）。
- `[历史冲突]` 实际阴影仍有 5 档：token 三档之外还有 `shadow-lg`（dropdown 子菜单 `dropdown-menu.tsx`）、`shadow-sm`（Switch thumb）。候选：全部收敛到 token 三档；优先级待定（视觉影响小）。
- `[已确认]` z-index 现状散落（z-10 表头/列表 overlay、z-20 图 dock、z-30 hover 卡、z-50 OperatorAlerts 与 Radix 弹窗、z-[60] 时间轴 tooltip、z-[90] WelcomeTransition，见 `GraphToolbar.tsx:212`、`OperatorAlerts.tsx:84`、`FleetTimeline.tsx:209`、`WelcomeTransition.tsx:142`）但无层级表。**约定**：Radix 弹窗体系（z-50）之上不再新增同级覆盖；页面内局部叠放优先复用 z-10/z-20/z-30。`[待确认]` 是否引入 `--z-*` token 层级表（§14 待确认 5）。
- `[已确认]` 滚动条：全局 `::-webkit-scrollbar` 10px + ink-3 30% 混色 thumb（`app.css:315-332`）；`ScrollArea` 组件内另有同视觉的实现（`web/packages/ui/src/scroll-area.tsx:32-38`）。两者视觉一致，新增滚动区二选一即可，不必两者都加。
- `[已确认]` 间距 token（2026-12-10）：`--zrcin-space-1/2/3/4/6/8` = 4/8/12/16/24/32px，与大屏面板及 FORGE 栅格的固定刻度同源。全局页头改为 16px 上下内边距、8/24px 行列 gap；指标卡 gap 12px、内边距 16/12px，HUD 计数条 12/16px；新增通用间距一律读 token，不再用 `clamp()` 或任意 `[Npx]`。面板 body 仍 `p-4`、弹窗 `p-6`，控件横向内边距走 `--zrcin-control-pad*`。图谱 overlay 的容器单位（`cqi/cqb`）属于画布命中几何，不用这套 token。

### 5.5 态势页统一规则与四个组件（2026-12-08）

四条规则（新代码按此写，旧页面存量不强行回改）：

1. **固定间距刻度**：只用 `--zrcin-space-1/2/3/4/6/8`（4/8/12/16/24/32px）。面板 body `p-4`，块间 `gap-4`，卡内行间 `gap-2`/`gap-3`；新增块不再用 `clamp()` 或任意 `[Npx]` 间距。
2. **字体与大屏同族、数字对齐**：标签与说明走上表 sans 档位（`text-meta/caption/body`），字体栈已含 JetBrains Mono 与打包的 Noto Sans SC Variable，因此正文的拉丁与中文都与大屏同一字面；计数、日期、比例仍加 `zrcin-nums`（tabular-nums），同一列数字右对齐。
3. **灰阶分层只用一个强调色**：底色 `card/surface-*`、分隔 `hairline`、文字 `ink-1/2/3`；`primary` 只给「正在发生」与「最大一类」（在跑执行、今天那根柱、构成最大条）。趋势不按成功/失败另上红绿——失败数只在 `title` 与读屏摘要里说。**登记例外（2026-12-09）**：运行态势页用 `--actor-1..8` 做执行者身份编码（画布槽位、运行意图卡与待派发前沿行、变更流 intent 行），按意图 ID 稳定取色、不表达判定——「是谁」的信息没有语义色可借用，8 档低饱和标识色是唯一诚实表达；其余页面不使用。**登记例外（2026-12-10）**：`--signal-attention`/`--signal-live` 从大屏的 hot/ok 引入，只给「在跑/此刻」与「在线/已接入」两类小面积状态（BoardCounters 在跑数、StatusIndicator online），不是第二个 CTA 调色板。4. **所有元素共用对齐边**：工具条、指标条、两张图与外层内容列共用同一条内容边（外壳 `p-3` + `gap-3`）与 `gap-4`；内容列不写 `mx-auto max-w`（宽屏会把整页推到页头右侧），构成图标签列固定 72px、计数列 40px；主内容两行从 `xl` 起按 2:1 分。

四个组件的尺寸：

| 组件 | 尺寸规范 |
|---|---|
| 侧边栏 `ConsoleRail` | 桌面 216px、≥1440px 228px、收起 56px；移动顶栏 52px、抽屉 280px（上限 85vw）。 |
| 指标卡 `StatTile`（态势页） | 内边距 16px；数值 21/1.08 等宽（与 FORGE 遥测数值同档），标签与说明 11/16；三列一格，1px hairline 分隔（`.zrcin-dashboard-metrics` 覆盖 fluid 版）。 |
| 趋势图 `RunTrendChart` | 绘图区 112px、轴标签 16px、卡片 body 最小 208px；7 天逐柱标日期，30/90 天只标首/中/尾；柱距 8px（>7 天收到 1px）；今天 `primary`，其余 `ink-3/45`。 |
| 构成图 `FactCompositionChart` | 卡片 body 最小 208px；最多 5 行 + 「其余 N 类」合并行；行距 8px、条高 6px，标签列 72px、计数列 40px；最大一类 `primary`，其余 `ink-3/45`。 |

工具条与布局：`.zrcin-dashboard-toolbar` 把 `--zrcin-control(-sm)` 覆盖为 32px，控件仍读 token；工具条 `p-2`、`gap-2`，高 48px。态势页「趋势 : 构成」与「目标/阻塞 : 下发」两行从 `xl` 起按 2:1，窄于 `xl` 单列。两图共用 `InsightFocusBoard`：点卡片头部的放大键让该图原位铺满整行，另一张退成底部缩略条，点缩略条即切换；焦点是组件本地状态，不写 URL、不触发导航，刷新后回到并排。实现：`views/Overview.tsx`、`components/OverviewInsights.tsx`、`lib/overview-insights.ts`，回归测试 `tests/overview-insights.test.ts` 与 `tests/overview-insights-view.test.ts`。
- `[已确认]` 运行态势页（`?view=situation`）是 `agent-display` FORGE 大屏的 React 复刻（2026-12-09 起不再嵌 iframe）：`views/Situation.tsx` 外包 `<Page title="运行态势">` 提供全站统一页头，`situation/forge/ForgeSituation.tsx` 按 1920×1080 设计画布渲染中央星核 + 左右侧卡片 + 底部四块遥测 + 状态条，原大屏顶部标题/统计行与星核标注卡已移除，顶部只留全屏按钮；样式在 `forge.css`，星核由 `ForgeCore.tsx` 画 2D 画布（吸积盘与粒子，左右卡片端口驱动线束）。数据 `board`/`changes`/`usage` 经 `situation/forge-data.ts` 映射成 `ForgePayload` 直接渲染；F 键或页内「全屏」进入沉浸，Esc 退回。原页的深空调色板、方角细线面板与画布动效是登记例外，不走其他页的 token/动效规则；其余页面的底色、控件尺度与间距自 2026-12-10 起按本节 token 向它对齐；面板字号按 12px 基准（<16px 档位比原页大 20%）。旧账本 HUD 版本留在 `views/SituationLedger.tsx`，不再作为当前界面规范。

- `[已确认]` 态势页运行时间线：条形的右端只在「未暂停项目里的在跑运行」才走到「现在」；没有 `ended_at` 的已结束运行停在最后一条事件（`last_event_at`），连事件都没有就停在起点——暂停后条形不再随刷新增长（`FleetTimeline.tsx` 的 `runBarEnd`，`fleet-timeline.test.ts` 锁定）。
- `[已确认]` 实例态势页（`views/Fleet.tsx`）的项目卡状态位读整个项目，不只读 commander 的阶段：暂停/未就绪优先；commander 活跃时仍显示其阶段；commander 空闲但 `runs.running` 或运行中的意图 > 0 时显示「在跑 N」，卡内副行改说执行侧在跑什么，不再写「等待下一次唤醒」（`lib/fleet-status.ts`）。卡片「累计 N tok」取账本全部 run 的合计（与项目页头同源），不是时间线携带的最近 30 条。回归测试 `web/tests/fleet-status.test.ts`、`internal/fleet/fleet_test.go`。
- `[已确认]` 页头主题菜单不显示中文说明：明暗按钮只留图标、系列按钮只留序号与英文代号，中文说明只进 `aria-label` 供读屏器使用（`Page.tsx`，`theme-toggle.test.ts` 锁定）。

## 6. 公共组件目录、变体、状态、使用边界和复用规则

组件库 `web/packages/ui/src/`，统一从 `@cyber/ui` 导入（`index.ts` 导出约 80 个名称）。以下为核心组件契约；完整清单见 `web/packages/ui/src/index.ts`。

### Button（`button.tsx`）

- 何时使用：所有动作。变体：`default`(实心 CTA)、`destructive`、`outline`、`secondary`、`ghost`、`link`、`soft`，以及 `active` 布尔 props（`aria-pressed`）。尺寸：`default/sm/xs/lg/icon/icon-sm/icon-xs`。
- 禁止：用 `soft`/`active` 之外的方式自造主色 tint 按钮；用 `outline` 当 CTA；每页多个 `default` CTA（代表现状：Projects 页只有"新建项目"一个实心 CTA，`views/Projects.tsx:223-232`）。
- 状态：`focus-visible:ring-2 ring-ring/60 ring-offset-2`、`disabled:opacity-40`、active 下沉由全局 `scale: 0.985` 承担（`app.css:345-348`）。
- 内建忙碌态（2026-12-07）：`loading` 让按钮 disabled + `aria-busy`，内容替换为旋转指示（继承按钮文字色）；`loadingLabel` 补忙碌文案。提交/保存/上传类按钮一律用 `loading`，不再手拼 `Spinner` 进按钮；弹窗里要交代「提交中 → 已创建」的整段状态时用 `SubmitButton`（见下）。按钮外的局部忙碌仍用 `Spinner`（`role=status`）。

### Input / Textarea / Select / Checkbox / Switch / Field（`input.tsx` 等）

- 何时使用：表单一律用这些，字段包裹一律用 `Field`（label 一行 12px ink-2，error/hint 11px 且互斥：错误显示时 hint 卸载，两者不叠加）。
- 允许变体：Input/Textarea/Select 无 size 变体（高度统一读 `--zrcin-control`，见 §5.4）；Select/Checkbox/Switch 受控用法走 Radix data-state。
- 禁止：绕过 `Field` 手写 label/错误文案结构；给 Input 写自定义 focus 环（用组件自带 `ring-ring/50`）。
- 关键状态：hover `border-ink-3/40`；focus-visible `border-ring/60 + ring-ring/50`；disabled 统一 `opacity-40`（Input/Textarea 额外 `bg-muted` + `border-border`）。表单校验错误可见态由 `main.tsx:28-36` 的 `:user-invalid` / `[data-user-invalid]` 全局规则承担（写 `aria-invalid` 的同一更新里写 `data-user-invalid`）。
- `[已确认]` `Field` 向「第一个元素子节点」注入 `id` 与 `aria-describedby`，控件自带的 `aria-describedby` 排在前面并被保留（`field.tsx:37-54`）；错误槽常驻、`grid-rows-[0fr]→[1fr]` + opacity 150ms 展开收起（`motion-reduce` 关闭过渡），所以错误出现/消失不顶动整块表单。`aria-invalid` 仍由控件自己写，`Field` 只负责名字与描述。

### Steps / ChoiceCards / TagPicker / SubmitButton（表单原语，2026-12-12）

契约测试 `web/tests/form-primitives.test.ts`。

- `Steps`：多步表单的步骤条（`ol aria-label`，默认「步骤」），当前步 `aria-current="step"`；已完成步是可点的按钮（只许回退），后续步不是交互元素，不让人跳过必填块。状态不只靠颜色：完成的步把序号换成勾。
- `ChoiceCards`：少量互斥选项的图文卡（`role=radiogroup` + 每张 `role=radio`），卡面自带图标、标题与一行说明，不留单独的圆点；方向键移动选择、roving tabIndex 与原生单选组一致，`attributes` 用于透传 `data-*`。用它替代「拿 Chip 当单选」：Chip 是可反选的过滤标签，场景卡是必居其一的选择。
- `TagPicker`：长列表多选，选中项落成可删标签。触发器是 `aria-haspopup="listbox"` 的按钮（读屏名来自 `label`），展开后是搜索框 + `role="listbox"`；搜索匹配 label 与 description，Enter 取首个匹配，空查询 Backspace 删末标签，标签自带「移除 X」按钮。放进 `Field` 时必须由调用方传 `id`：`Field` 只给第一个元素子节点注入 `htmlFor`/`aria-describedby`。
- `SubmitButton`：提交按钮的唯一形态，`phase: idle | loading | success`；三层标签叠放定宽、图标槽原位换 `Loader2`/`Check`（150ms），按钮宽度不跳；`loading` 期间 disabled + `aria-busy`，当前阶段文案写进 `aria-label`。成功态短暂停留后由调用方关闭弹窗（`NewProjectDialog` 320ms、`CreateIntentDialog` 280ms），停留值写在各弹窗的 `SUCCESS_HOLD_MS`。
- 禁止：在这四个原语外再手写单选组/多选列表/提交态；用 `animate-*`（`motion-safe:animate-spin` 除外）或新 keyframe 做状态过渡；给提交结果另造 toast（当前没有 toast 体系）。

### Dialog / Sheet / DropdownMenu / Popover

- `[已确认]` 弹窗体系零并行：`src/` 中所有弹窗走 `@cyber/ui`（9 个 `*Dialog.tsx` + 6 处非 Dialog 命名文件 + `ConfirmProvider`），无直接 Radix 导入、无 native `<dialog>` 渲染（`main.tsx:20-58` 的 native dialog CSS 是面向未来的渐进增强，当前无使用者）。侧滑一律 `Sheet`（移动导航 `ConsoleRail.tsx:54-65`、报告预览 `views/Reports.tsx`）。
- 使用边界：模态表单/确认 → Dialog；右侧详情面板/移动导航 → Sheet；按钮挂菜单 → DropdownMenu；非模态富内容 → Popover。
- 禁止：新写 overlay/backdrop/portal；在 Dialog 之外自实现 Esc/焦点圈定。
- `[历史冲突]` Dialog 与 Sheet 成对漂移：遮罩 `bg-black/60+blur-[2px]` vs `bg-black/40+blur-sm`，背景 `bg-popover` vs `bg-surface-1`，Header 间距 `space-y-1.5` vs `space-y-2`（`dialog.tsx:18,42` vs `sheet.tsx:18,28`）。
- `[已确认]` 全局确认走 `useConfirm()`（`confirm-dialog.tsx`），Provider 在 `main.tsx:104` 注入中文默认文案（确认/取消/关闭）。危险操作 `destructive: true`。已知实现缺陷：并发调用覆盖 resolver（§14 待确认 6）。

### Chip / Badge / StatusIndicator / StatTile / Meter / Callout / EmptyState / Skeleton / Spinner

- `[已确认]` 分工：
  - `Chip`：可点的过滤标签（active `border-primary/35 bg-primary/12 text-primary`）。
  - `Badge`：非交互标签，语义色变体 `success/warning/caution/info/primary/danger/muted/outline`。根节点是 `span`（`inline-flex`），可合法放进按钮或行内文本；`size="sm"` 是紧凑小圆角档。手拼 pill 已退役（2026-12-07）：SideNav 计数徽章、Fleet/CommanderCard 的 wake 芯片、「通用请求」「命中」「项目已删」与依据事实 id 芯片全部换 `Badge`。
  - `StatusIndicator`/`StatusDot`：状态枚举一行（`idle/running/success/error/pending/warning/info/online`，running/pending 带 pulse）。
  - `StatTile`：纯文本指标（无外壳）；带外壳的指标块用 `Panel` + `.zrcin-stat`。
  - `Meter`：进度/占比（`role=progressbar`）。
  - `Callout`：通知/错误/提示块（tone：info/primary/success/warning/destructive/ai），`role=status`。
  - `EmptyState`：空态（默认/`compact` 两档）。
  - `Skeleton/SkeletonList/SkeletonCard`：数据加载占位；`Spinner`：按钮/局部忙碌。
- `[已确认]` "成功"判定色 = `--success`（绿）：`StatusIndicator.success` 与 `Callout.success` 一律 `text-success`，不再使用品牌红表达通过。
- `[历史冲突]` 语义色变体集合不齐：Badge 无 `ai`、Callout 有 `ai` 无 `caution`、StatusIndicator 无 `caution/ai`、StatTile 无 `info/ai`（各组件 variant 定义）。新组件需要 `ai`/`caution` 时优先给对应组件补 variant，而不是局部手写 tint。
- `[已确认]` 列表行复用 `ListRow`（active = `bg-primary/[0.09]` + inset 2px primary 左标）；大列表选中行也可手写同一 inset 阴影（现状 9 处重复，见 §14 冲突 8），新代码优先 `ListRow`。

### 复用规则

- `[已确认]` 新建任何 UI 前先搜 `web/packages/ui/src/index.ts` 与 `web/src/components/`；同类结构（指标条、分栏页、骨架拼法）先找代表页面照抄结构：指标条 → `Overview/Fleet`；分栏页 → `Runs/Messages` + `WorkspaceSidebar`；列表+详情 → `Runs`。
- `[已确认]` 业务组件目录 `web/src/components/`；页面私有子组件允许放 `views/` 同文件或 `components/graph/`（图谱域），不再新开平级目录。

### 集成新增的业务卡片与边界（2026-12）

- `[已确认]` **卡片挂载位置**：项目文档页只留三份文本编辑与修订历史；范围规则（围栏）与出口代理的编辑器挂在项目设置页（`views/ProjectSettings.tsx` → `components/ScopeRulesCard.tsx` 的 `ScopeRulesPanel`/`EgressProxyPanel`），一份资源只有一个编辑入口，项目文档页不重复挂载；任务定义卡在项目设置页只读摘要起点/目标/约束并深链回项目文档。设置页追加实例红线（`views/Settings.tsx` 的 `RedlinesPanel`，`components/RedlinesPanel.tsx`）、观测导出（`ObservabilityPanel`，`Settings.tsx:1050`）、可选工具（`OptionalToolsPanel`，`Settings.tsx:827`）、技能库（`SkillsPanel`，`Settings.tsx:916`）、Hub 生效配置并排视图（`HubConfigPanel`，`Settings.tsx:729`）。逐行增删的行编辑器（规则行、命令行、域名行）沿用 RouteChainCard 的行卡先例：行控件 `aria-label` + placeholder，不加每行 Field 标签；服务端逐字段错误按行内 `role="alert"` caption 放回出错的那一行（`components/ScopeRulesCard.tsx`、`components/RedlinesPanel.tsx`）。
- `[已确认]` **报告行的下载项与过期明细、漏洞库评分（2026-12-09）**：报告列表 ready 行的下载项是 index.md（`views/Reports.tsx`）；stale 徽标的悬停文字列出断言版本已变的结论（`报告 vN / 账本 vM` 逐行，截断加「仅列出前 20 条」，`views/Reports.tsx` 的 `changedFactsTitle`）。漏洞库条目详情的评分区是一个 mono 输入框（aria-label「CVSS 向量」），失焦或回车显式保存（向量长且度量大小写敏感，防抖会在输入半截时发 400）；分数（`.zrcin-nums` mono）与等级徽标只渲染服务端 `PUT /api/vulns/{id}/vector` 返回的那份，非法向量的原因以 `role="alert"` caption 显示在输入框旁、输入原样保留（`views/Vulns.tsx`；回归测试 `web/tests/report-stage1.test.ts`）。报告详情（ready 报告的结论明细）的每条结论标题行，按结论的事实 id 对到本项目漏洞库条目的 `source_id`，条目有分数时显示与漏洞库同一份分数与等级（`.zrcin-nums` mono + 现有 Badge，同一套渲染，`views/Reports.tsx` 的 `ReportFindingItem`）——读取是详情打开时按项目取一次列表（地址里没有项目时不取：project 缺省的查询是整库）、内存按 `source_id` 建索引的读侧 join，失败只影响评分显示、不动结论明细也不弹新横幅；没有向量或账本无对应条目就什么都不显示，评分不进 findings.json、不进报告模板、不进账本。
- `[已确认]` **复核记录的引用核验与报告检查项文案（2026-12-09）**：漏洞事实详情的每条复核记录下，`quote_check` 的逐条引用一行渲染——原文 mono（`.zrcin-break`，与所在存量文件同款 11px 档）加结论 Badge（匹配 success／未匹配 danger／未核验 muted），只有命中行尾带「证据」入口（`onPreviewEvidenceByID` 走面板现有的 `EvidencePreview`，不新造预览组件）；没有 `quote_check` 的旧记录不渲染任何引用区（`components/FactClaimDetail.tsx`、`components/graph/GraphNodePanel.tsx`）。报告页检查项里 `evidence_quotes` 的文案「引用核验：N 段，M 段未在证据中定位」由结构化字段拼出（`quotes_total`/`quotes_unmatched`，字段缺失回退 rule 名；`views/Reports.tsx`），整个 Detail 是悬停文字（含未匹配引用原文）。回归测试 `web/tests/report-stage1.test.ts`。
- `[已确认]` **漏洞事实详情的发起复测（2026-12-09）**：「核验记录」标题行放唯一一个「发起复测」按钮（outline，`RotateCcw` size-3.5 aria-hidden）与最新状态徽标（复测中 info／仍可复现 danger／已修复 success／无法确认 muted，title 带结论语义与断言变化提示）；进行中按钮禁用。台账由面板随详情拉取（发起后 2 秒轮询一次直到出结论；复测收口后重读一次详情，复核记录列表跟得上徽标），按钮动作走面板回调，被拒的原因写进面板 note（`components/FactClaimDetail.tsx`、`components/graph/GraphNodePanel.tsx`；回归测试 `web/tests/report-stage1.test.ts`）。
- `[已确认]` **十段剖面分节是共用组件（2026-12-09）**：漏洞详情抽屉与报告预览共用 `components/VulnSections.tsx` 的 `DetailSection`（自然标题分节，缺的段整段不渲染）与 `VulnProfileSections`（等级与依据 → 类型 → 影响资产 → URL → 描述 → 测试账号与会话上下文 → 复现步骤 → 危害 → 修复建议）；两页来源不同的两段由槽位交给调用方——描述段从 `description` 传入（详情用 summary/doc、报告用 findings 的 description），复现步骤的证据引用从 `renderStepEvidence` 传入（详情按 evidence_by_source 映射开库内预览，报告按报告内相对路径开 EvidencePreview，不传按纯文本照录）。报告体例的「首屏判决书」（等级段里跟一句话终局危害）只在报告侧传 `impactLine`；漏洞详情的影响行在列表行上，不传。回归测试 `web/tests/report-page.test.ts`、`web/tests/vuln-profile.test.ts`。
- `[已确认]` **漏洞详情的证据按原文读（2026-12-12）**：详情打开即内联证据，默认选中复现步骤引用的第一份在库副本（`lib/evidence-preview.ts` 的 `defaultEvidencePath`，没有步骤引用才退回列表第一份）。`lib/http-raw.ts` 把证据读成三类记录：完整报文（请求/响应两栏）、执行者的一行摘要、以及 `## <METHOD> <URL> <说明>` 备注行加随后的响应（`mode:'note'`，请求协议与请求头如实缺）；同一文件里后出现的 `## <说明>` 段按原位置渲染成备注卡，不再被并进上一条正文。JSON 证据（`lib/evidence-json.ts`）按缩进重排，顶层字符串字段本身是 JSON 文档时另开「内嵌 JSON」块（对象存储返回的 Terraform state 即此形），提交记录尾行 `HTTP:<code>` 留在文末。解析失败仍回落到原来的 `<pre>`，渲染不改写原始字节。没有 profile 的旧条目：有等级就摆「等级与依据」，末尾直说缺剖面并指到底部「按证据补写」；标题区等级缺失显示「未标注等级」，不留空。回归测试 `web/tests/http-raw.test.ts`、`web/tests/evidence-json.test.ts`、`web/tests/vuln-profile.test.ts`。
- `[已确认]` **报告列表行与预检计数（2026-12-09）**：报告行两行——标题（`Meta.Title`，旧报告没有标题时按项目名与生成日期在界面拼显示标题，项目名与页头眉题同源走 `ProjectChromeContext`，不写回数据；标题按钮是行的唯一打开入口）+ 状态灯｜小字行（`rp_` 编号 · 结论数 · 各等级计数带 `severityDot` 色点只显示非零桶 · 校验一句 · 时间 · 下载；`report.json` 的 `has_replay` 为真时并列「复现包」replay.zip 下载项，预览页头同此）。状态只留状态灯一处，stale 的悬停明细在状态灯上；「账本变更后过期」徽标删除。校验收成一句（「校验 N 项全过」／「N 项未过」，数字全部来自 `Check` 结构化字段；有未定位引用追加「引用核验 N 段 M 未定位」），点这句打开预览并直接落在校验明细页签；内部规则名不平铺在列表上。「预检」面板删除：页头 `meta` 槽一个「可入报告 N 条」计数，Popover 承载明细（已撤回、未进过报告的事实清单、读不出来／未过自身校验／版本未知三类点不上数的报告），加载中与生成中是纯文本，读不到时点按重试。ready 行下载项为「下载」（index.md）与「复现包」（`has_replay` 为真才有）；draft 行写「正文待生成」。回归测试 `web/tests/report-page.test.ts`、`web/tests/report-stage1.test.ts`。
- `[已确认]` **报告预览是重建的文档（2026-12-09）**：抽屉 `DetailSheet` 新增 `4xl` 档（正文 + 左目录两栏需要比 3xl 更宽的阅读面，本档现只有报告预览使用）。头部固定标题（显示标题）、状态、下载；其下 Radix `Tabs` 两个页签「正文｜校验明细」。正文页签是按 findings.json 重建的文档，不再渲染 index.md 原文：概况（各等级计数）、每条漏洞一块（带 `vuln` 键的行走共用 `VulnProfileSections` 十段；旧四项体例照常渲染描述/复现方式，不摆十段空节），描述与复现方式经 `MiniMarkdown` 渲染，证据与正文里的 `evidence/…` 链接点开抽屉内的 `EvidencePreview`（`reportEvidencePreviewFile`）。左列窄目录（概况 + 每条漏洞，来自条目清单不解析正文标题）点击 `scrollIntoView`，容器 `@container`、`@3xl` 起两栏、窄容器退到正文顶部一排入口。校验明细页签列出每条规则一行（结果徽标、规则名、原因原文、结构化计数行），未过的排前面、组内保持原顺序。`MiniMarkdown` 补两个能力：围栏代码块的语言作为右上角小字标注（语言行不进代码正文）；行内链接 `[text](href)`——http(s) 渲染为锚点开新页，相对路径仅在传入 `onLink` 时渲染为入口按钮（报告预览用它把 `evidence/…` 路由进证据预览），危险协议（`javascript:` 等）两种模式都保持字面。`MiniMarkdown` 另支持 GFM 管道表格：表头后紧跟同列数的分隔行才成表，单元格仍走同一套行内解析，表格容器自己横向滚动，不撑宽正文；回归测试 `web/tests/report-page.test.ts`、`web/tests/mini-markdown.test.ts`。
- `[已确认]` **报告页的生成设置（2026-12-12）**：报告页左栏顶部一张卡，上半行是项目级开关「自动生成报告」（`@cyber/ui` 的 `Switch`，`aria-label="自动生成报告"`，`text-ui text-ink-2` 标签 + `text-meta text-ink-3` 一行口径：漏洞入库达到通知通道级别门槛、与目标达成时自己出稿并推送，关闭时只手动生成），下半是生成前附加要求（`report-instructions`，与开关同一张卡、一条 hairline 分隔）。开关状态读 `GET /p/<id>/api/reports/settings`，写 `PUT` 同一路径，取值只认服务端返回；读不到时开关 `disabled` 并在行下用 `role="alert"` 的 `text-caption text-destructive` 说明原因，不拿「关闭」冒充没读到的值。自动报告的开关不再出现在通知通道表单里（`lib/notify-fields.ts` 已删 `auto_report` 字段，通道只提供目的地）。回归测试 `web/tests/report-page.test.ts`、`web/tests/notify-fields.test.ts`。
- `[已确认]` **运行窗口卡片与页头徽标（2026-12-14）**：项目设置页右栏「出口代理」之后挂「运行窗口」卡（`components/RunWindowPanel.tsx`），与同栏卡片同一套只读 + 编辑形态——只读态一行：状态徽标（未配置 outline／已启用 success／已停用 muted）加 mono 摘要 `每日 HH:MM–HH:MM · 时区`；未配置时一句「未配置：项目不受时段限制。」。右上角 `编辑`（outline xs，`Pencil` size-3.5）进入编辑态：`Switch` 启用、启动时间与暂停时间两列 `Field`（hint 给 `每日 HH:MM` 与跨午夜说明）、时区占满一行（hint `IANA 名称`）；底部 `保存`／`取消`（xs），未改动时保存禁用。保存走 `PUT /api/run-window`：整份校验，被拒时 400 的原因留在卡内的 destructive Callout、编辑态不关；全空保存即清除配置，保存响应直接写回卡片。半填的草稿计入页面未保存提醒。窗口关闭时页头出「窗口外」徽标（warning，sm，悬停为暂停原因；`views/GraphView.tsx`），概览的下一步一句写成「原因。下次启动 MM-DD HH:mm:ss。」（`lib/project-status.ts`，本地时间）。卡片本身不显示「当前在窗口内／外」：那是页头的状态，不在两处重复。
- `[已确认]` **WAF 识别卡片与 WAF 停驻的等人工卡（2026-12-14）**：项目设置页右栏「运行窗口」之后挂「WAF 识别」卡（`components/WafPolicyPanel.tsx`），与同栏卡片同一套只读 + 编辑形态——只读态：状态徽标（未配置 outline／已启用 success／空策略 muted）加三行定义列表（封禁状态码、限流状态码、挑战页特征；空的一组写「无」，取值 mono 逐条列出），存了出站最小间隔时多一行「N 毫秒」；只有间隔没有识别项时仍标「空策略」，并写明间隔不会生效；清单里存了通不过校验的策略时卡内出 warning Callout 写原因。右上角 `编辑`（outline xs，`Pencil` size-3.5）进入编辑态：两个状态码 `Input`（hint「逗号分隔」）两列，挑战页特征 `Textarea` 三行（hint「每行一条，按子串匹配响应正文」），出站最小间隔 `Input`（hint「WAF 停住后点「继续」的那一轮生效；留空不减速」）；底部 `保存`／`取消`（xs）。没有预置数值。状态码里出现不是整数的记号、间隔里出现不是 0 或正整数的记号时各自当场点名（destructive Callout）并禁用保存，不静默丢掉。四项全空保存即清除配置；服务端拒收时 400 原因留在卡内、编辑态不关；半填的草稿计入页面未保存提醒。控制面登记的 WAF 等待在等人工卡（`components/OperatorWaitCard.tsx`）上以 warning 徽标显示原因（`wafReasonLabel`：WAF 封禁／挑战／限流），按钮写「风险已解除，继续派发」，不出「等你操作」；运行行的取消标签是「WAF 停住」（`lib/format.ts`）。点「继续」后带出站减速的那次运行在图上的运行摘要行（`components/graph/RunSummaryLine.tsx`）里加一个标记：进行中写「出站减速中」，结束后写「出站已减速」。
- `[已确认]` **事实详情的写稿剖面与漏洞库的按证据补写（2026-12-14）**：图谱右侧事实面板对带 `profile` 的 vuln 事实渲染同一套 `VulnProfileSections` 十段分节（与漏洞库详情、报告预览共用 `components/VulnSections.tsx`，缺的段整段不渲染），定级依据（`severity_note`）与等级同段出现；复现步骤的证据引用是账本证据 id，命中详情原件清单的给行内预览入口（走面板现有证据预览），不中的按纯文本照录；非 vuln 事实与没有剖面的事实一个剖面标题都不出现，剖面只来自详情读取，图谱的轻量记录不带全文（`components/graph/GraphNodePanel.tsx`；回归测试 `web/tests/fact-profile-detail.test.ts`）。漏洞库条目详情底部动作区放唯一的「按证据补写」按钮（outline，`FileText` size-3.5 aria-hidden，与「核验」同区同资格：未撤回、未 orphaned、项目在），点击先过 `useConfirm` 确认框，讲清两次代价（真实模型运行消耗 token；落账即新的断言版本，已有核验记录不再对它生效）；发起走项目面 facts 接口，失败原因原样显示在动作区的 destructive Callout，排队中/已排队禁用按钮（`views/Vulns.tsx`；回归测试 `web/tests/vuln-backfill.test.ts`）。
- `[已确认]` **漏洞库列表行与详情的骨架分节（2026-12-09）**：列表行＝等级色条（行左缘 3px，`format.ts` 的 severityDot 色系，不引入新 hex；色条是阅读标记，选中态仍走 `bg-primary/[0.09] + .zrcin-selected`）+ 等级字与 CVSS 分数（mono `.zrcin-nums`，无分数缺省）｜主列＝目标（`profile.assets[0]`）+ 标题（**单行截断**：`truncate`，全文进 `title` 悬停）+ 一行影响（`profile.impact`，**两行截断** `line-clamp-2`；旧条目回退的两行摘要同款）｜状态位（时间在上，已撤回/复核未通过/项目已删三枚徽标与证据计数小标竖排其下）。行顺序由服务端 `List` 决定（等级降序、同级时间降序），前端不重排。行内证据只留计数小标（点击打开详情），32 位哈希文件名不进列表；行内核验按钮删，动作在详情底部；页头「一键核验」降为 outline（本页无实心 CTA）；计数只在页头 meta 一处（筛选计数带 `role="status"` live 语义）。「复核未通过：…」整行说明删，理由收进徽标 title。详情：条目带结构化剖面（`profile`）时按十段自然标题分节（等级与依据／类型／影响资产／URL／描述／测试账号与会话上下文／复现步骤／危害／修复建议，名称在 SheetTitle），**详情不截断**（全文照录，`SheetTitle` 与各段保持 `zrcin-break`），数据里缺的段整段不渲染；复现步骤的请求块用 mono inset，步骤证据引用经镜像的 `evidence_by_source` 映射走现有 `EvidencePreview` 预览，映射不中的引用按纯文本照录。旧条目（无 `profile`）按现状布局（摘要 + 详情/复现），不摆空段，doc 空态只答「没有写入详情」。评分与元信息收进 `DisclosureCard`：评分折叠时已评的分数与等级作 `collapsedPreview` 可见，展开才出现输入框（显式保存、`role="alert"` 错误照旧）；元信息默认折叠。回归测试 `web/tests/vuln-profile.test.ts`。
- `[已确认]` **行级破坏性操作走 `useConfirm({destructive:true})`**：Hub 会话删除（`views/HubSessions.tsx`）、扫描作业取消与技能覆盖/删除（`views/ScanJobs.tsx`、`Settings.tsx` SkillsPanel）。409 守卫原因（如 `session_run_running`）原样上屏，不换成通用文案。
- `[已确认]` **概览页项目资产构成**（2026-12-12）：漏洞日历之后、项目状态之前一张 `Panel`，读项目面 `api.assetMembers()`（60s 轮询），`lib/asset-graph.ts` 的 `overviewAssetComposition` 固定三类 IP / 域名 / 接口地址——`service` 与 `endpoint` 合并为接口地址，`root_domain`/`subdomain` 合并为域名，`app` 与未知类型不冒名；三行沿用构成图配方（标签列 72px、计数列 40px、条高 6px，最大一类 `primary`、其余 `ink-3/45`），空库给「资产库」入口。只挂项目概览，不在资产页重复。回归测试 `tests/asset-graph.test.ts`、`tests/overview-tabs.test.ts`。
- `[已确认]` **运行态势页（2026-12-09，同日按操作员反馈重做观感）**：项目级大屏，2026-12-12 起收进概览页的第二个 tab（`?view=overview&tab=situation`，tab 条「概览 / 运行态势」），`Page scroll={false}`。数据只有三个来源：外壳轮询的 board（prop 传入，不自拉）、`api.changes` 游标续拉（5s，`flow.ts` 按 seq 去重合并）、`api.usageBreakdown`（15s）。结构：顶部计数条（意图四态/事实/线索/证据/运行；没上报显示「未知」不显示 0）→ 主体三列（左 280px：指挥官卡 + 运行中的意图脉冲；中 1fr：账本环流画布；右 300px：前沿/最近事实/完成的意图；应用内全屏时左右放宽到 320px）→ 底部 200px（账本变更流 ｜ 用量拆分，缺桶显示「—」）。容器 ≥900px 时三行网格锁进视口、面板内部滚动、整页无滚动条；容器 <900px 时画布排到计数条之后其余面板之前（320px 高、第一屏可见），下面单列堆叠、整页滚动。执行者标识色 `--actor-*` 铺到整页：运行中意图卡（左缘 2px 色条、圆点、上下文占用条——`Meter` 的 `fill` 覆盖）、前沿行圆点、变更流里 intent 行的圆点；DOM 侧经 `style` 写 `--zrcin-actor: var(--actor-N)`（token 引用）由 `.zrcin-actor-*` 工具类消费；指挥官相关一律 `--primary`；语义判定（就绪/受阻/前提变化）仍是语义徽标；没有意图归属的行保持灰阶。画布只动真实的账本变更（`situation/flow.ts` 纯函数：事实/证据汇入核、意图 pending 流出、done 落核；复核等未点名类型只在变更流可见）；画布拿不到 2D 上下文时显示「画面不可用」，数据面板照常。全屏：页头按钮或 F 进入应用内覆盖层，外壳据此不渲染侧栏，Esc 或再按 F 退出。实现在 `views/Situation.tsx`、`situation/{flow,stage,palette}.ts(x)`；回归测试 `tests/situation-flow.test.ts`、`tests/situation-page.test.ts`。
- `[已确认]` **HUD 框架是态势页专用的面板变体（2026-12-09）**：`.zrcin-hud`（柔角 `var(--radius-sm)`、1px `border-border`、无阴影）+ `.zrcin-hud-title`/`.zrcin-hud-count`（骑在上边框上的等宽 eyebrow，形如「01 / 运行中的意图」，计数右侧对齐）+ `.zrcin-hud-metrics`（计数条，1px 缝格线）+ `.zrcin-hud-rows`（行间 hairline）+ `.zrcin-actor-dot/-edge/-text`（消费 `--zrcin-actor` 的标识色工具类）。**作用范围仅态势页**（`.zrcin-hud-*` 类只出现在 `views/Situation.tsx` 与 `app.css` 的定义处）；理由：大屏需要细线仪表框架与高密度等宽标签，厚重的浮置卡片会把画布衬成「贴在普通页面里的图」。全站其余页面继续用 `Panel`/`zrcin-panel` 的卡片配方，圆角随全局令牌一起更新。字号仍只用 ramp 档位。
- `[已确认]` **执行环境页**：执行器 tab 顶部 Hub 状态条（`views/HubCard.tsx`：Hub 本地模型加载状态 StatusIndicator（不代表节点或 4zrcin 实际推理模型可用性）+ provider/model + 版本 + 配置徽章）；「会话」tab 是 Hub 全量会话列表（`views/HubSessions.tsx`：归属徽章 project/unknown、含已关闭 Chip、游标分页）；「扫描作业」tab（`views/ScanJobs.tsx`：提交表单 + 列表 + 产物弹窗，进行中 5s 轮询，其余不轮询）。
- `[已确认]` **会话页**：整页是一块浮置工作面——外层只补 `pt-3`，左右边由外壳 `p-3` + `gap-3` 决定，左右两栏（会话列表 / 过程视图）包在同一张 `rounded-xl border border-hairline bg-card shadow-soft` 卡片里，卡片外沿与页头外沿重合、滚动都发生在卡片内部（`web/tests/console-layout.test.ts`）。正文形态四种：默认落在共享现场（board 视角：前沿 / 活跃流 / 热事实，`console/SharedScene.tsx`），其次是与指挥官的对话、执行会话、无会话意图；页面上唯一的写作入口是指挥官对话下方的输入框（收件人固定为指挥官），其余只读，意图在各自的对话框里写。执行会话右栏是单页过程视图（2026-12-16 重做，读 `?mode=summary` 折叠事件流），结论先行——结论区一块面板在最前（状态词、一行合计、结论全文，运行中显示最近的模型文本），其下是登记的事实（每条一行，超过 6 行折叠）、平铺行列表与页尾事件流折叠块。平铺行列表是一块面板、行间细线分隔，行不是卡片；每个工具调用一行（工具名 + 参数首行 + 成败 + 时长），连续推理并成一块（首行预览），错误与警告自成一格；收起的行是按钮，展开才经 `GET /api/runs/{id}/events?from=&to=` 取原文区间渲染全过程（取后缓存），展开区是行内底色区域（`role=region`，与展开的行共用底色），不嵌套卡片。行内布局按容器宽度分一/两/三行三档：每行受行宽约束、文字格内截断出省略号，标记芯片上限收到 6rem（证据：`web/src/console/ProcessView.tsx` 的行内布局类名与 `web/tests/process-view.test.ts` 的源码锁）。图标只用 lucide-react 并加 `aria-hidden`，成败有勾/叉图标与「失败」文字不只靠颜色，运行中脉冲带 `motion-safe:` 前缀，无新增入场动画；文字用字号档位（`text-eyebrow` / `text-caption` / `text-ui` / `text-body`）与 `.zrcin-*` 工具类；全站字体栈已含 JetBrains Mono（CJK 由打包的 Noto Sans SC Variable 承担），命令、路径与 ID 仍用 `.zrcin-mono` 保持现有结构。执行会话右栏有旁路提问的安静入口（图标 + 角标，无文字标签，`console/SideQuestions.tsx` 的 `SideQuestionsEntry`，8s 轮询保角标）：桌面在右栏内开侧板（`@3xl` 侧栏，`@3xl` 以下走 `Sheet` 抽屉）；面板只有问答流、输入框与停止，答案经 SSE 快照流式渲染，历史保留在挂载期内。回归测试 `web/tests/side-questions.test.ts`。子会话卡只在运行中的执行会话挂载（`web/src/console/SubagentsCard.tsx`，5s 轮询在跑的子会话）；附件块对图片附件给 24px 本地缩略预览（objectURL，`web/src/console/ConsoleView.tsx:356` + `web/src/console/attachment.ts` 的 `isImageAttachment`，发送清空/移除时 revoke）。**共享现场是默认视图**（2026-12-11，`web/src/console/SharedScene.tsx`）：左栏常驻「共享现场」入口，选中态存 `console.selection`；右栏三块面板按账本渲染——① 意图流 `frontier` 按热度降序（`frontierMarkers` 标记唤醒/共享前提/可并行/无前提/前提已变，热度只排序不拦派发），行尾「派发」走 `api.runIntent` 显式调用并显示返回的 run id 或被拒原因；② 活跃流 `running_intents` 一行一条 run，读 `RunPulse` 最近动作/上下文/静默与 `Run.dispatched_by`，点在跑行下钻到原过程视图；③ 热事实 `hot_facts` 未消费优先、只读提示不生成意图。board 由外壳统一轮询后作 prop 传入（`GraphView` → `ConsoleView`），本页不自拉 `/api/board`、不连事件流、不吸底跟随。回归测试 `web/tests/console-shared-scene.test.ts`。
- `[已确认]` **会话页的指挥官卡片与对话**（2026-12-14；同日重做观感，加思考中、@ 意图与上传）：左栏「共享现场」之后挂「指挥官」卡片（`console/CommanderThreadEntry.tsx`）——状态点（读外壳已有 board 的阶段）、「指挥官」与未读角标（`bg-primary/12` 芯片，`aria-label="N 条未读"`），下一行按钮「对话 · 阶段」加一行阶段详情（`text-meta`，截断）。选中后右栏是对话（`console/CommanderConversation.tsx`）：`ol[aria-label="与指挥官的对话"]`，一条一行分两侧，28px 安静身份标（§11.5）贴底对齐；气泡 `rounded-xl`，靠说话人那一侧的内角收成 `rounded-br-md` / `rounded-bl-md`，自己的 `bg-primary/10` 无边框，指挥官的 `border-hairline bg-surface-2`，`px-3.5 py-2 text-ui`、`dir="auto"`、`whitespace-pre-wrap`。消息里没有名字行——在哪一侧就说明是谁；时间只标在连着同一个人的最后一条下面（`text-meta`），自己的消息带一个投递位置图标（Check / Clock，未送达才写文字），上报、提问这类非普通说话才带标记。正文里的 `@in_x` 是可点的芯片（`bg-surface-3 text-primary`），附件行是带 Paperclip 的文件条（链接到内容接口）。**对话车道（2026-12-16）**：输入框发送走 `POST /api/commander/chat`——消息不再唤醒决策轮，由 `purpose=commander-chat` 的对话轮承接（`RoundRow` 复用，事件流连新 run id）；决策轮唤醒的轮次不进对话。发送成功即回显（回执的 `message_id` 造行），投影推来同一条按应用事件 id 交还；已有对话轮在跑（409 `commander_chat_busy`）与出错在输入框上方一行报出。**思考中**：对话轮在回复之前就进对话（`RoundRow`，`commander-round.ts` 的 `roundIndex` 把它排在开始之后的第一条消息之前；进对话的只有对话车道的轮，与唤醒原因无关，决策轮不进对话）——同款气泡，首行是状态（最近一次调用，`text-ink-3` 截断；还没有内容时是三个 `motion-safe:animate-pulse` 的点），其下推理内容 `text-ink-3`、正文 `text-ink`，各限高滚动，正文后面一根闪烁的输入光标；一轮结束收成一行（「思考过程」或「这一轮没有回复」，`Button size="xs" variant="ghost"`），没有说明段。输入框（`console/CommanderComposer.tsx`）在滚动区之外：上方附件条（名字、大小或「上传中…」、移除），中间自适应高度的 `Textarea`，底行左侧两个 `icon-sm` ghost 按钮（Paperclip 上传、AtSign 引用）与右侧 `icon-sm` 发送（ArrowUp）；字数只在只剩 400 字内时出现；`@` 列表是输入框上方的 `rounded-lg border-border bg-card shadow-elevated` 浮层（`role="listbox"`，id 用 `font-mono text-primary`）。页头在对话选中态不显示「SSE 已连接」，通信流状态只在不是实时接收时出现。对话与运行中的执行会话一样吸底到最新一条。回归测试 `web/tests/commander-conversation.test.ts`、`commander-round.test.ts`（纯函数）、`commander-conversation-view.test.ts`（渲染）与 `commander-chat-lane.test.ts`（车道发送、占线与回显交还）。
- `[已确认]` **战场知识页**：经验库 tab 只读（`views/JevLibrary.tsx`：节点状态卡 + Claim/Reflex 两表，ListRow 可聚焦）；没配 JEV 显示 destructive Callout + 重试，`status=off` 显示「已关闭」徽标 + 说明行，不当错误也不当空库。
- `[已确认]` **等你回答的请求，在入口落地的地方就能回答**（2026-12-11）：链接把操作员带到哪里，回答控件就在哪里，不把人再指回另一页。会话页：等人工的意图单独成组「等你操作」，它的执行会话在意图说明卡下方渲染等你操作卡；概览收件箱已随待办块迁到决策页「待你处理」tab（2026-12-12）：指挥官的授权请求那一行有「回答」，写下的处理说明原样提交（留空才只标记已处理），意图等人工那一行点进该意图的会话；访问与交接页：人工操作请求与授权请求记录页用同一张卡、同一个回答框——曾把人指回概览（「去概览收件箱处理」）。回答控件不假设请求是扫码登录：没有关联浏览器时不出「准备登录浏览器」与浏览器归还提示（`components/OperatorWaitCard.tsx`、`components/AuthorizationAnswer.tsx`、`console/model.ts` 的 `operatorWaitOf`；回归测试 `web/tests/operator-answer.test.ts`、`web/tests/waf-policy.test.ts`）。
- `[已确认]` **图谱折叠冷节点（2026-12-08）**：开关在图谱筛选卡「画什么」一组里（`components/graph/GraphFilters.tsx` 的 `collapseCold` checkbox，`aria-label="折叠冷节点"`），默认关，偏好存 `localStorage['graph.coldCollapsedOn']`（与 `graph.coldDimOn` 同一风格）；口径：终态（done，或 pending 带停止字段的 stopped；parked 可重开、不算终态）且深度 ≥ 2、连通块 ≥ 2 的意图/事实/虚环在视图模型层收起，布局与命中测试不可见（`graph/cold-nodes.ts`，纯函数）；开启时图例标题行显示「已折叠 N 个」，为 0 不显示（`components/graph/GraphLegend.tsx`）。回归测试 `web/tests/graph-cold-nodes.test.ts` 与 `web/tests/graph-cold-collapse-ui.test.ts`。
- `[已确认]` **图谱覆盖卡片与装饰粒子层（2026-12-10）**：筛选、工具条、时间轴、图例、指挥官、终点、缩略图与节点面板统一用 `var(--radius-sm)` 柔角、1px hairline、冰蓝/琥珀冷光角标与一道静态冷光扫面（`app.css`；不新增 keyframe）。`GraphFx.tsx` 在交互画布之后挂一张 `aria-hidden` + `pointer-events-none` 的装饰 canvas：冰蓝粒子、琥珀/薄荷低强度流线只做氛围，不承载事实/意图/线索；取色走 `useGraphPalette()`，`prefers-reduced-motion` 只画一帧，页面隐藏或离屏停 rAF。回归测试 `web/tests/fa3-app-css.test.ts`、`fa3-graph-canvas-a11y.test.ts`、`graph-panel-contract.test.ts`。
- `[已确认]` **意图对话框的技能与验收清单**（`components/CreateIntentDialog.tsx`）：技能走 `TagPicker`（选项来自实例技能库，对话框打开时读一次；选中落成可删标签，库里已消失的残留选择提交时过滤）；验收清单是独立信息组——每一项一行（标识 + 标准 + 删除键），空清单只给一个虚线「加一项」按钮，有了条目才出现「口径」选择（空清单上选分母没有意义）；提交按钮是 `SubmitButton`。
- `[合法变体]` 状态卡 + 表格的业务页（HubSessions、ScanJobs、JevLibrary）是「列表+详情」形态的分栏页变体：单列 Panel + 行列表，不引入新的页面骨架；沿用 §8 的骨架/空态/错误三态与 §6 的 ListRow/Badge/Chip。
- `[已确认]` **资产页是「关系画布 + 侧栏清单」两栏（2026-12-16，第二版形态）**：`?view=assets`（`views/AssetsGraph.tsx`）左画布（`components/AssetCanvas.tsx`，高 420px）+ 右「资产清单」侧栏（`@container` + `@3xl` 分栏，320px；窄容器上下堆叠、画布在上），数据取 `api.assetMembers`（根资产 + 下级的现有分组，不在前端重推覆盖态）。**画布只承载结构**：pill 节点（类型色描边 + mono 标签 + 覆盖状态点，取色走 `useGraphPalette`）、实线从属边与虚线解析边（子域名 `record_value` → IP，`assetCorrespondence` 纯函数只读服务端 attrs，缺解析记录就不连）；布局是 `lib/asset-graph.ts` 的 `layoutAssetGraph`（纯几何 + xorshift32 固定种子，可复现），平移/缩放/复位相机与命中测试照 `TunnelCanvas` 配方。**数据行全在清单里**：根行 + 缩进子行（`assetRowMeta` 的派生摘要：服务=名字·端口、端点=方法 路径），行高 28px 级、hover `bg-surface-2`、选中 `bg-surface-2`；画布与清单共用一套过滤（查询语言 + 覆盖 Chip）与同一个 `Sheet` 详情。页头 meta 给根资产数/实体数/已测；图例一行（类型色 + 实线=从属 · 虚线=解析到）。`global_asset_id` 只作稳定身份键，界面不显示。形态史：星点画布（数据被压成色点，不可读）→ 按根资产分大卡（IP 与域名拆两张卡，对应关系看不见）→ 本版画布+清单；两段失败原因登记在 §14.11。
- `[已确认]` **概览页的漏洞日历热力图（2026-12-11，2026-12-12 置顶并加短窗）**：`components/VulnCalendar.tsx` 挂在 `views/Overview.tsx` 内容区首位（控制条之后；运行趋势 / 消耗 / 事实构成三卡紧随其下，再往下是资产构成与项目状态），数据是 `api.vulns({project, limit:5000})` 的 60s 轮询（与页内其他轮询同一档，不额外拉一次全库）。卡片右上五档时间范围：过去一年 / 近半年 / 今日 / 最近一小时 / 最近三十分钟。聚合在 `lib/vuln-calendar.ts`，一律按浏览器本地时间：前两档落 53×7 / 26×7 日格、首列对齐周日，今日落 24 小时格，短窗落 60 / 30 分钟格（以当前时刻收尾）；当格最高严重度只决定红阶深浅（同一红色相，等级越高越红），不借用语义色；空格不着色也不编数据；悬停给该格计数与等级拆分，页脚标本地时间口径。只做展示聚合，不改漏洞等级也不判断结论是否成立；配色走 token，明暗两主题各看一档。格列按卡片宽度等分（最小 11px，再窄就横向滚动），格子用 `aspect-square` 随列宽放大，月标签跟着整周首格的本地日键走。
- `[已确认]` **操作员待办在决策页，不在概览（2026-12-12）**：概览不再渲染收件箱卡；决策页新增第二个 tab「待你处理」（`?view=commander&tab=inbox`），内容仍是 shell 那一次 `api.operatorInbox` 轮询的同一份状态与同一张 `components/OperatorInboxCard.tsx`，四态（有待办/没有待办/读取失败/还没读到）照旧；rail 的待办数字徽标跟着块从「概览」移到「决策」。概览页只保留项目状态、趋势与工作现场（`views/CommanderInbox.tsx`、`views/CommanderView.tsx`、`views/GraphView.tsx`；回归测试 `web/tests/commander-inbox.test.ts`、`web/tests/shell-poll-ownership.test.ts`）。
- `[已确认]` **概览页首屏与工作现场布局（2026-12-12）**：漏洞日历是第一屏，运行趋势 / 消耗 / 事实构成三卡紧随日历之后（`xl` 起 1.7 : 1.15 : 1 三列、拉伸轨道等高；点放大原位铺满整行，另两张收成底部缩略项），再往下才是资产构成与项目状态；目标进度、阻塞原因与下发同处一行，靠栅格轨道拉伸到同一高度，长的列表由 `max-h-[28rem]` 截断滚动；最近事实 `col-span-full` 整行铺在这一行下方（`views/Overview.tsx`）。最近事实与运行与投递诊断默认展开，收起后按路径记在会话里；事实列表超过 320px 由自身滚动。
- `[已确认]` **工具目录按项目读取，工具调用留在项目（2026-12-14）**：应用目录「工具」tab（`views/ToolDirectory.tsx`）读的是项目面的 `/p/<项目>/api/tools` 与 `/api/tools/runtime`（`internal/api/api.go`）——宿主命令、有证据的工具、arsenal 文件与工具根目录；实例面没有这条路由，所以应用目录虽在实例级，这一 tab 先选项目（页内一行项目选择，没选时只有一句说明，不发请求；项目壳的旧「工具箱」书签跳过来时带 `?project=` 直接选定）。「全部工具」仍是日志调用、宿主声明、arsenal 三处证据的并集，AI 工具没有 `!` / `/skill:` 前缀也能看到 `github_search` 一类名字。项目侧的调用记录留在执行环境「工具调用」页（`views/ToolCalls.tsx`）：成对 `tool_call` / `tool_result` 的参数摘要、结果预览（长文本可展开）、成功/失败、耗时与运行 id，结果经 `redactSecrets` 后才出进程；调用排行按次数、失败率与均耗时排序。`web/tests/tools.test.ts`、`web/tests/applications-tabs.test.ts`、`web/tests/global-shell-assets.test.ts` 锁定。
- `[已确认]` **应用目录是实例级页面，承载 MCP、技能、工具与消息，设置页不再有 MCP 与技能库（2026-12-11；2026-12-12 改为四 tab）**：`/g/?view=apps`（`views/Applications.tsx`，入口在全局壳导航「应用目录」，`GlobalShell.tsx`）——MCP 服务器注册表按 scan 节点共享、同一节点的所有项目共读一份，挂在项目壳里等于同一份配置有 N 个入口，所以它跟实例设置同级。版面：页内 4 tab（`?tab=` 驱动，默认「工具」，`GlobalShell.tsx` 解析，坏参数退回默认）——「MCP」＝逐服务器表单（`McpServersPanel`，MCP 服务器配置的唯一编辑入口）＋页内「分享配置」片段；「技能」＝实例技能库（`components/SkillLibrary.tsx`，上传 zip、同名覆盖确认、删除确认，原设置页「工具与扩展」里的技能库迁来）＋宿主声明的 `/skill:` 命令（只读，`views/Skills.tsx`）；「工具」＝按项目读取的工具目录（见上条）；「消息」＝原通知中心的全局设置、通道与投递历史（`views/Notifications.tsx` 作为页内组件复用，旧 `?view=notifications` 落到该 tab）。办公协作与外部 Agent 清单已删除：前者的通道配置本来就在消息 tab，外部 Agent 只是 MCP 注册表的入口。表单字段：别名、本地命令/远程 URL 二选一、参数（每行一个）、工作目录、环境变量与请求头（每行 `KEY=VALUE`）、工具挂载（全部 / 指定；`tools: null` 与 `[]` 是两种状态，不合并）、启动/调用超时；提交前仍走 `@/lib/settings` 的 `parseMCPServersDraft`，保存契约不变。分享片段按当前表单生成、可复制，读回密钥显示为 `***`。读取失败时徽标写「读取失败」并就近给重试，不把空草稿说成「MCP 未启用」。设置页 `ExtensionsPanel` 只剩 Tavily 搜索凭据（面板名「搜索凭据」、按钮「保存搜索凭据」），MCP 的编辑入口全站只此一处，`web/tests/mcp-visibility.test.ts`、`web/tests/mcp-form.test.ts` 与 `web/tests/global-shell-assets.test.ts` 锁定。
- `[已确认]` **执行器页（2026-12-14 起只剩机器列表）**：`?view=runtime&tab=executors`（`views/Executors.tsx`）是执行环境唯一的机器列表：本机、手工接入的 scan 与本地 cyber-audit 一台一卡（`MachineCard`），卡片四段——标题与徽标、关键信息（类型／接入／地址）、宿主运行态（`lib/nodes.ts` 的 `hostPresentation`）、绑定与终端操作。数据只读 `/api/nodes`（4 秒轮询）；绑定与设默认走 `PUT /api/nodes`，接入命令走 `GET /api/nodes/join`（一次取一条命令，不再区分共享目录）。执行器舰队登记（`/api/executors`）、SSH 部署与添加弹窗已随其后端退役：页面没有添加/部署/移除控件，也没有资源表盘（`components/ResourceGauge.tsx` 与 `lib/resource-gauge.ts` 已删）。
- `[已确认]` **同实体协调与会话健康建议（2026-12-13）**：概览页目标/阻塞那一行下方新增两块只读面板（`components/CoordinationPanel.tsx` 与 `views/Overview.tsx` 的 `RunAttentionPanel`，均 `xl:col-span-2`）。协调面板读 `board.coordination`：实体占用行显示 `entity_ref`、「N 在跑」「N 动作」徽标与「看意图」入口，标题区给出「只读提示，不拦派发」；两组有界列表都显示「已显示/总数」（`entities.length/entity_total`、`unreconciled.length/unreconciled_total`），超出时打「已截断」徽标；未对账动作按 `no_fact` / `no_entity` 分别写「同实体之后没有新事实」与「未登记实体」，并写明「提示落一条状态事实即可消除；不拦动作、不挡派发」；没有登记实体的在跑意图只计数并写「按未知列出，不从标题推断」。健康建议面板读 `board.run_attention`，每行是 run id 与 `detail`，标题区写「只提示，不自动停止」。两块在数据为空时整块不渲染（缺失显示为缺失，不给零填充对象）。frontier 行新增「跨目标前提」标注（`f.premise_out_of_scope`），措辞写明「只作类比参考，不构成本目标证据；不拦派发」。回归测试 `web/tests/coordination-panel.test.ts`。
## 7. 表单、表格、导航、弹窗、反馈与危险操作规则

- `[已确认]` **表单**：`Field` 包裹 + `Input/Textarea/Select`；**hint 只写四类内容**——格式与取值约束（「逗号分隔」「每行一条」）、单位（「小时；0 关闭自动检查」）、留空/0 等特殊取值的含义（「留空跟随实例」）、生效前提（「仅对「漏洞入库」生效」）；机制解释（是否派发门槛、数据给谁看）与写法教学不进 hint，一句话混两类时只留约束那半句，label 已带的信息（必填、单位）不重复。校验错误用 `[data-user-invalid]`（与 `aria-invalid` 同步写，`main.tsx:28-36`）；只读配置态显示"配置由操作员直接写在 cyber.yaml"文案（`views/Settings.tsx:222`、`components/GuardrailPolicyCard.tsx:62`）。输入行只放控件与单位，「当前值/默认值」这类状态句子进 hint 行——它曾与数字框抢同一行，把 280px 字段列里的输入框压到 109px（`views/Settings.tsx` 的流量捕获上限，回归测试 `tests/fa1-settings-ui.test.ts`）。设置页大表单区用 `.zrcin-settings` 容器（控件高度对齐 token，`app.css:652-673`）。
- `[已确认]` **多步表单与校验时机**（2026-12-12，`components/NewProjectDialog.tsx`）：字段多到一屏放不下时拆 `Steps`，一步只放该步的字段（名称/场景 → 两段长文本 → 约束文档与选项）；`下一步` 时校验本步、失败就停在原步并聚焦出错字段，已填的字段随输入即时清掉错误，错误只在「试图离开这一步」或提交后出现，不在键入过程中提前报错；步骤切换是同一块面板换内容（`zrcin-view-enter`），不新开弹窗。需要点选少量方案时用 `ChoiceCards`（场景卡），不拿 Chip 顶替单选。
- `[合法变体]` **列表/表格**：无统一 Table 组件，现状用 `Panel` + 行元素；行 hover 用 `.zrcin-hover-row`（`app.css:545-550`），选中行样式见 §5.2。宽列在窄容器下的显隐用容器查询（图谱列表，`app.css:819-840`）。
- `[已确认]` **导航**：rail 项 = `SideNav`（`aria-current="page"`，badge 数字 >0 才渲染，字符串 badge 表示未知态，`SideNav.tsx:53-70`）；页级 tab = `TabBar` 或 `SettingsTabs`，统一由 `Page` 放在页头下方、滚动体之外（`Page.tsx` 的 `tabs` / `PageTabsContext`），`TabBar` 自身 URL 驱动、roving tabIndex、`aria-orientation`、`aria-controls`，选中态由 `.zrcin-tab-glide` 的单胶囊承担（`TabBar.tsx`）；表单/面板内 tab = `Tabs`（Radix），留在内容区。项目壳的 `ProjectDock` 是底部纯图标快捷条（概览/图谱/会话 + 新建意图），只在图谱与运行态势之外出现，不替代 rail：图标靠 `aria-label`/`title` 命名，当前页用 `aria-current` + 2px inset 标记，外壳为实色卡片（`components/ProjectDock.tsx`、`views/GraphView.tsx`）。
- `[已确认]` **弹窗**：见 §6 Dialog/Sheet。弹窗高度上限现状散落（`max-h-[90dvh]/[92dvh]/[85vh]/[88vh]`），新弹窗统一 `max-h-[90dvh]` 与 `max-w-lg/xl/2xl` 三档之一。
- `[已确认]` **GitHub 线索登记为连接**（`views/GitHub.tsx`）：候选解析结果只在确认弹窗里显示地址与认证摘要，不渲染凭据；操作员选项目、经 `useConfirm` 明确确认后，才用所选项目的 `/p/<id>/api/ops/connections` 登记，线索不会自动落地（`web/tests/api.test.ts`）。
- `[已确认]` **GitHub 检测规则编辑**（`views/GitHub.tsx`，2026-12-10）：规则面板与查询/线索同构——`Panel` + 网格行（启用开关、名称/ID、类别、级别、正则、编辑/删除），`SearchField` 按 ID/名称/正则过滤，`builtin_changed` 用 `Callout tone="warning"` 提示并可同步新增；编辑弹窗为 `max-w-2xl`，正则用等宽 `Textarea`，下半区是样本试跑（命中只显示行号与原值片段，不写文件）。删除规则与「恢复内置」都走 `useConfirm({destructive:true})`。
- `[已确认]` **反馈**：操作结果用 `Callout`（tone 语义见 §6）；按钮忙碌用 `Button` 的 `loading`/`loadingLabel`，按钮外的局部忙碌用 `Spinner`/`motion-safe:animate-spin`；实时状态点用 `StatusIndicator`/pulse。
- `[已确认]` **动作与回执文案只承诺代码实际做的事**（2026-12-11）：按钮写动作名，回执写这个动作的结果和下一步归谁，不写之后可能发生的动作。共享现场的「派发」按钮的回执写起跑的 run id 或被拒原因（并发已满、项目暂停），不预先承诺起跑必然成功（`web/src/console/ConsoleView.tsx`；回归测试 `web/tests/console-shared-scene.test.ts`）。
- `[已确认]` **危险操作**：全局确认 `useConfirm({ destructive: true })`（如删除项目 `DeleteProjectDialog` 外的一切确认）；破坏性按钮 `Button variant="destructive"`；待执行的危险操作进度条用 `.zrcin-progress-indeterminate`（全站唯一 keyframe，`app.css:590-597`）。

## 8. 加载、空数据、错误、成功、禁用和无权限状态

### 8.1 加载

- `[已确认]` 分工：页面 chunk 下载 = `PageSkeleton`（仅 3 处 Suspense fallback：`GlobalShell.tsx:163`、`GraphView.tsx:985,1003`）；数据首载 = 页面内 `Skeleton/SkeletonList/SkeletonCard`（34 个文件使用）；局部忙碌 = `Spinner`。首屏骨架只在 `firstLoad = loading && !data` 时出现，避免刷新闪骨架（代表：`views/Overview.tsx:280-292`）。
- `[已确认]` `PageSkeleton` 形状对齐 Page（header 单行标题 + 控件高动作占位 + 指标卡 + 列表卡）且刻意静止无入场动画，页头与 `Page` 共用同一个高度来源 `pageHeaderMinHeight`（`PageSkeleton.tsx:18-48`）。
- `[历史冲突]` `Settings` 模型/账号 tab 无首屏骨架，直接渲染空值/禁用字段（`Settings.tsx:68-105`）；图谱画布用居中状态胶囊替代骨架（`GraphPanel.tsx:1019-1028`，属合法替代）。

### 8.2 空数据

- `[已确认]` 一律 `EmptyState`（icon + title + description + 可选 action）；侧栏/窄容器用 `compact`（30 个文件使用，代表 `views/Projects.tsx:285-296`、`views/Runs.tsx:413-434`）。空态区分"没有数据"与"无匹配结果"两种文案。
- `[已确认]` **空态只回答两件事：这里为什么是空的、下一步点哪里**。能照做的一句、或操作员必须知道的前提/副作用（如「已有旧运行不会自动补采」「Hub 上没有扫描节点时提交会被拒绝」）可以留；解释内部机制与写入者的、预言「之后这里会显示什么」的、讲实现由谁提供的描述删；内部状态名（如 `orphaned`）不进界面文案。下一步动作能用按钮表达的用 `action` 槽，不写进描述；筛选无结果有「清空筛选」按钮时描述删；错误类空态（标题「读取失败」、description 放错误信息）不适用本条。

### 8.3 错误

- `[已确认]` 三级呈现：shell 级（项目索引失败 → destructive Callout + 重试，`GlobalShell.tsx:141-157`）；Page 级（`chrome.error` → header 下 destructive Callout，`Page.tsx:132-136`）；页面级（各列表/面板自己的 Callout + 重试）。部分失败保留上次成功数据并配 warning Callout（`Overview.tsx:272-276`）。
- `[已确认]` **同一错误一个出口**：页面级状态（如设置页共享的 `settings.error`）只渲染一次、色调一致（destructive），各面板不得为同一数据源各出一遍（`Settings.tsx:62-67`，回归测试 `web/tests/settings-error.test.ts`）。面板自身的操作/保存错误语义不同，照旧就近显示。
- `[待确认]` 全仓无 ErrorBoundary（`grep` 无 `componentDidCatch`/`getDerivedStateFromError`），渲染异常会让子树空白（§14 待确认 7）。

### 8.4 成功

- `[已确认]` 成功判定色 = `--success`（绿）。

### 8.5 禁用与无权限

- `[已确认]` 无页面级权限门：所有导航项都渲染；能力级限制表现为"状态 badge + 解释文案 + 禁用按钮"（`lib/access.ts` + `components/BrowserOccupancy.tsx:28-111`、`views/Access.tsx:610-624`）。
- `[已确认]` 401 → `redirectToLogin()` 跳 `/login`（`lib/api.ts:259-260`）；403 → 按错误码映射 destructive Callout 并说明只有操作员可执行（`lib/documents.ts:64-75`、`components/IntentContextEditor.tsx:310`）。
- `[已确认]` `lib/access.ts` 只管浏览器现场租约（`canOperateBrowser`），不是通用 RBAC；命名易误导，勿据名复用。

## 9. 桌面、平板、手机端的响应式策略

- `[已确认]` **断点体系**：
  - viewport 断点（Tailwind 默认）：`sm` 640 gutter/换行、`md` 少量表格列、`lg` 1024 rail 折叠 + 页头一行不换行（meta 行进入一行收缩态、账本计数折进「在跑」下拉，§4.2）、`xl` header 右对齐、rail 加宽、账本计数平铺回归、`2xl` 少量多列；`min-[2200px]` 用于 gutter/标题/控件尺寸放大（`Page.tsx:29,82-154`、`app.css:649-660`）。
  - 页面容器查询：分栏页面统一在 `@3xl` 变两列（会话页 `console/ConsoleView.tsx:632-633` 外层 `pt-3` + 圆角卡片内的 `flex-col @3xl:flex-row`、Knowledge `views/Knowledge.tsx:187-188`、Playbooks `views/Playbooks.tsx:231-232` flex-row），配 `WorkspaceSidebar` 做窄容器 disclosure 折叠（`WorkspaceSidebar.tsx:29-33`（`className` 落在根 div——行容器的直接子项，百分比宽度才有基准）：按钮 `@3xl:hidden`、内容 `@3xl:flex`，会话页默认收起、选中会话即收）。
- `[已确认]` **图谱是命名容器**：`.zrcin-graph-stage { container: graph / size }`，overlay 尺寸用 `cqi/cqb` + `env(safe-area-inset-*)`，不看 viewport（rail/dock 压缩画布时 viewport 查询失真，`app.css:675-716`）。新图谱 overlay 必须沿用该体系。
- `[已确认]` **图谱覆盖卡片沿用大屏面板配方**：筛选、工具条、时间轴、缩略图、节点面板与左下卡片栈都用半透明 `rgba(8,11,16,.82)` / `rgba(5,7,10,.74)`、1px hairline、`var(--radius-sm)` 柔角与 9px 冷光角标（`app.css` 的 `--graph-panel/--graph-card/--graph-line/--graph-line-2` 映射到共享 `--forge-*` 令牌；大屏 dark 像素值未变）。只覆盖图谱容器，全局 `Panel` recipe 不随之变化。
- `[已确认]` **大屏亮色是浅色仪表盘 + 纸面星核（2026-12-10）**：亮色主题翻转 `.forge-screen` 的面板、文字、线条与角标；星核的 WebGL 加色混合在白底上会洗白，因此亮色不跑它——`.gl` 只清成 `--background` 纸色，星核改由 2D 层用 `--ink-1` / `--primary` 画墨线（星尘、三条吸积弧、视界盘与辉光），总线、端口刻度、流光与彗星改用 `multiply` 复合，总线文字取 `--ink-2/3`。画布与面板因此同在一块冷白纸面上；暗色仍是 WebGL 深空星核。回归测试在 `web/tests/situation-forge.test.ts`。
- `[已确认]` **触摸目标**：`pointer: coarse` 下 dock 手柄 8px→24px（WCAG 2.5.8，`app.css:803-812`）；图谱命中区同理扩大（`GraphCanvas.tsx:462-472`）。
- `[已确认]` **移动高度**：根节点 `100dvh` fallback（`app.css:259-265`）；移动端限高用 `dvh`（20 处），底部留白 `env(safe-area-inset-bottom)`（11 处，如 `Messages.tsx:155`）。
- `[已确认]` **移动导航**：`<1024px` rail 变顶栏 + Sheet 抽屉（§4.1）；抽屉内保留焦点圈定与 Esc，`overscroll-contain` 防滚动链。
- `[已确认]` **态势页窄屏**：`w<760 || w/h<1.05` 时隐藏设计画布、把整屏当星核舞台，不再测量侧卡片端口；几何由 `forgeGeometry(...)` 纯函数给出（`ForgeSituation.tsx`），375/390 与 768 竖屏的星核不再消失（`web/tests/situation-forge.test.ts`）。
- `[已确认]` **全局操作员提醒**：桌面固定右下角；命中同一窄屏判定时移到页头下方，不再压住态势页底部统计（`.zrcin-operator-alert`，`app.css`；`ui-conventions.test.ts` 锁定断点）。
- `[合法变体]` 矮视口降级：弹窗 `max-h-[90dvh]` 内滚。

## 10. 主题规则

- `[已确认]` 双主题：`dark`（默认、产品脸面）与 `light`（完整 token 集，`app.css` 的 `:root` / `.dark` 两套值一一对应）。切换由 `ThemeProvider` 在 `documentElement` 上 toggle `.dark` 类 + `localStorage['aspect-theme']`；`html` 的 `color-scheme` 跟随。
- `[已确认]` 系列：`ThemeProvider` 把选中的系列写到 `documentElement.dataset.series` 并持久化到 `localStorage['aspect-series']`（默认 `forge`）。系列只提供强调色对（`--primary` / `--primary-solid` / `--primary-solid-hover` / `--ring` / `--series-swatch`），明暗两套值分别定义在 `[data-series=…]` 与 `html.dark[data-series=…]`；新增系列必须两档都写。
- `[已确认]` 所有颜色必须成对定义于 `:root` 与 `.dark`；新增 token 必须同时给两个主题的值，并用完整颜色（不是 HSL 三元组，Tailwind v4 需要 `var(--x)` 自身可用，`app.css:18-22`）。
- `[已确认]` 画布/终端取色模式：先 `getComputedStyle` 读 token，读不到用与 dark token 同值的 hex 兜底；主题切换靠 `MutationObserver` 监听根类变化重解析（`web/src/graph/palette.ts:37-43`、`web/src/graph/use-palette.ts`、`components/NodeTerminal.tsx:35-50`）。FORGE 星核每帧比对 `classList` 与 `dataset.series`，变化时重读 `readStagePalette` 并重画静态曲线网。这是 canvas/xterm 消费 CSS 变量的唯一合法姿势。
- `[合法变体]` 图谱 DOM 图例与画布共用同一 palette 对象保持同色（`components/graph/GraphLegend.tsx:24,95`）。
- `[已确认]` `theme-color` meta 两档：暗 `#05070a` / 亮 `#f2f5f9`，各挂 `media="(prefers-color-scheme: …)"`（`index.html`）。运行中的 JS 同步（跟随手动切换）未做，仍是待确认项。
- `[历史冲突]` 影子调色板见 §14 冲突 1。

## 11. 内容、图标、图片、动效和无障碍要求

### 11.1 图标

- `[已确认]` 唯一图标库 `lucide-react`（63 个文件使用，版本 ^0.513.0，`web/package.json`）；常规 `size-4` 或 `h-3.5 w-3.5`，装饰性图标 `aria-hidden="true"`，纯图标按钮必须 `aria-label`。

### 11.2 品牌资源

- `[已确认]` 品牌图形仅两个资产：`web/public/zrcin-favicon.svg`、`web/public/zrcin-wordmark.svg`。字标用 `.zrcin-wordmark`（CSS mask + `var(--primary)` 单色着色：换明暗或换系列都跟着走，宽高比 443/265），通过 `Brand` 组件使用（`components/Brand.tsx:1-5`、`app.css` 的 `.zrcin-wordmark`）。禁止把字标当 `<img>` 或多色引入——登录/初始化页也改用同一文件的 mask，颜色取页面自己的 `--primary`（默认橙 `#ffc46b`，`cmd/zrcin/auth.go` 的 `authCSS`）。
- `[已确认]` 无插画/照片资产体系；`public/` 仅上述两文件。

### 11.3 动效

- `[已确认]` 允许的动效仅有：`motion-safe:animate-spin`（忙碌）、`animate-pulse`（运行中/骨架）、`.zrcin-progress-indeterminate`（危险操作进度）、`transition-colors/-transform`（120–160ms 级反馈，含 `.zrcin-tab-glide`、`.zrcin-filter-tile`、`.zrcin-card-touch`）、chevron 旋转、WelcomeTransition（见下）、图谱画布自身动效（`GraphFx.tsx` 的环境点阵无数据语义、不参与命中/读屏；连线粒子则在 `graph/render.ts` 的真实 `edgeCurve`/`pointOnCurve` 上流动，取大屏线束的质感：1–2.8px 细线配 4 点短尾与亮头，暗色 `lighter` 叠加、亮色按背景亮度切 `multiply` 并改用边自身颜色（`isPaperCanvas`），边的语义色不变；点级缩放退化为同一条直线，运行/链路线更亮，静默边按哈希稀疏取样并限帧预算，reduced motion 直接不画；两类动效都随隐藏页与离屏停 rAF）、运行态势页星核自身的 2D 画布动效（2026-12-09 登记：动效限于 `ForgeCore.tsx` 的吸积盘、线束粒子与脉冲环，prefers-reduced-motion 时静止；面板不加动画，文字、进度与遥测由真实账本数据覆盖）。
- `[已确认]` **入场动效例外（两处）**：登录后的 `WelcomeTransition`（2.4s、Web Animations API、任意输入跳过、单会话一次、reduced-motion 退化为淡入直切，`WelcomeTransition.tsx:1-16,113-126`）；`.zrcin-view-enter`（140ms opacity、`@starting-style`、reduced-motion 关闭）——挂在换视图时新挂载的 `Page`/`Situation` 根（骨架不参与），也用于弹窗内的内容替换：新建项目/新建意图的步骤切换，以及约束文档、验收清单行的出现（同一块面板换内容，不新开弹窗）。二者都不使用 View Transitions；新增例外需先在本文档登记。
- `[已确认]` reduced-motion 策略：只停移动部件不停颜色反馈；无限循环动画全局压成 1 次；`.zrcin-tab-glide`、`.zrcin-card-touch`、`.zrcin-filter-tile` 的 transition 关闭，过滤块的 `translateY(-1px)` 归零，选中的底色仍在（`app.css` 末尾的 `@media (prefers-reduced-motion: reduce)`）。

### 11.4 颜色字面量的合法边界

- `[已确认]` TSX/TS 中 hex/rgb 仅允许出现在：`graph/palette.ts`（画布兜底）、`situation/palette.ts`（态势画布兜底，与 dark 令牌同值）、`NodeTerminal.tsx`（xterm 主题兜底与选区色）、`graph/render.ts` 的派生 color-mix。其余位置一律 token。现状无违例。

### 11.5 无障碍

- `[已确认]` 已落实：全局 focus-visible outline；skip link（`main.tsx:37-57`）；`Page` 的 main landmark + `aria-labelledby`；`TabBar` roving tabIndex；`ConsoleRail` 抽屉焦点圈定；`Meter` `role=progressbar`；`Spinner`/`Callout` 的 `role=status`；live region 42 处、`aria-busy` 56 处（统计扫描）。
- `[已确认]` 2026-12-09 补齐原 §11.5 的五处无障碍缺口（按 UI/UX Pro Max 的 accessibility 规则）：`TabBar` 每个 tab 有 `aria-controls` 与稳定 id，三个调用方的面板带 `role="tabpanel"` / `aria-labelledby`（`TabBar.tsx`、`views/EvidenceHub|CommanderView|ExecutionEnv.tsx`）；`Skeleton`/`SkeletonCard`/`SkeletonList` 形状 `aria-hidden`（`PageSkeleton` 容器继续承担 `aria-busy`）；`ToggleGroupItem` 暴露 `aria-pressed`；`Field` 用 `useId` 把 hint/error 注入控件的 `aria-describedby`；`Callout` 关闭按钮可访问名改中文「关闭提示」。回归测试 `web/tests/ui-conventions.test.ts`。
- `[已确认]` 会话头像沿用侧栏的安静语言：28px 圆角方块（`rounded-lg` + `border-hairline` + `bg-surface-2`）里放 `ink-3` 的 lucide 图标（操作员 `UserRound`、commander `Sparkles`），不再用实心身份色圆底压汉字——白字压在冰蓝/薄荷/薰衣草底上只有约 1.5–2:1，深墨字也只是勉强合格，而色块本身比对话内容更抢眼（`views/ConsoleView.tsx` 的 `Avatar`，`web/tests/ui-conventions.test.ts` 锁定）。会话页指挥官对话的发言标（`console/CommanderConversation.tsx` 的 `SpeakerMark`）沿用同一套。

## 12. 技术实现约束

- `[已确认]` 技术栈：React 18.3 + TypeScript + Vite 6 + Tailwind CSS **v4**（`@tailwindcss/vite`，`@import "tailwindcss"` + `@theme inline`）+ Radix primitives + `lucide-react` + CVA + `clsx/tailwind-merge`。pnpm workspace：`@zrcin/web`、`@cyber/ui`、`@cyber/theme`（`web/package.json`、`pnpm-workspace.yaml`）。
- `[已确认]` 样式方案：**Tailwind 工具类 + `app.css` 的 `@layer utilities` 自定义类（`.zrcin-*`）**，无 CSS-in-JS、无 CSS Modules。图谱 overlay 的布局契约写在 `app.css` 无分层区（`app.css:675-686` 注释说明优先级理由）。
- `[已确认]` Tailwind 扫描源需显式指向组件库：`@source "../packages/ui/src/**/*"`（`app.css:9-10`），新增包源码目录时要补 `@source`。
- `[已确认]` `cn()`（`theme/src/utils.ts`）用 `extendTailwindMerge` 登记了 v4 自定义类组（ramp 字号 `text-eyebrow`/`text-meta`/`text-caption`/`text-ui`/`text-body`/`text-h1`–`h4`/`text-stat` → font-size，`text-ink-*` → text-color），调用方 className 覆盖按组生效；契约测试 `web/tests/cn-merge.test.ts` 锁定该行为。新增自定义主题类名时必须同步登记。
- `[已确认]` workspace 包以**源码方式**被消费：`vite.config.ts` 的 alias 把 `@cyber/ui`/`@cyber/theme` 指到各自 `src/`，无 dist 构建；改包源码即时生效，但包级 `typecheck`/`build` 脚本依赖 `dist` 类型（见 §14 待确认 10）。
- `[已确认]` 禁止新增的重复能力：路由库、第二弹窗体系、第二图标库、CSS-in-JS、自写 menu/overlay 原语、绕过 `Page` 的页面头、绕过 `ConsoleRail` 的侧栏。
- `[已确认]` 构建/测试：`pnpm build`（vite）、`pnpm typecheck`（tsc --noEmit）、`pnpm test`（node --test，`web/tests/`）。UI 行为修复按 AGENTS.md 配复现测试。

## 13. 新页面开发流程与验收清单

### 流程

以下顺序是现场判断的取材依据，不是强制步骤；无论走哪条路径，产出都必须满足本节末尾的验收清单。

1. 读本文档与代表页面（结构最近者：列表页看 `Projects/Runs`，分栏页看 `Runs/Messages`，仪表页看 `Overview`，设置页看 `Settings`）。
2. 用 `Page` + `Panel` 搭骨架（页边由外壳提供，页面不再自加横向内边距）；定 `title/meta/actions` 与 `scroll` 归属；选页面最大宽度（§4.2）。
3. 数据层：`firstLoad` 骨架（SkeletonList/SkeletonCard）、EmptyState、错误 Callout + 重试（§8）。
4. 交互：动作按钮（§6 Button）、危险操作 `useConfirm`（§7）、弹窗走 `Dialog/Sheet`（§7）。
5. 样式只用 §5 token 与 `.zrcin-*` 类；文字角色用 ramp；数字用 `.zrcin-nums`。
6. 响应式：先容器查询（`@container`/`@3xl`）后 viewport 断点；分栏页配 `WorkspaceSidebar`。
7. 有画布类内容才允许 hex（§11.4 模式）。

### 验收清单（均可搜索/操作/截图验证）

- [ ] 无 hex/rgb 字面量（`grep -rn "#[0-9a-fA-F]\{6\}" web/src/views web/src/components` 命中仅限 palette/终端）。
- [ ] 无裸 `animate-*`（全部 `motion-safe:`）；无新增入场动画。
- [ ] 字号：零裸像素且无 Tailwind 默认命名档位（构建 CSS 无 `.text-xs/.text-sm/.text-base/.text-lg`；源码扫描在 `web/tests/ui-conventions.test.ts`；应用层 arbitrary 只允许 11/12/13px 三档存量且不超基线），验证命令 `grep -rhoE 'text-\[[0-9.]+(px|rem)\]' web/src web/packages/{ui,theme}/src | sort | uniq -c`。
- [ ] 弹窗来自 `@cyber/ui`；确认框走 `useConfirm`；危险操作 destructive。
- [ ] 首屏有骨架、空态有 `EmptyState`、错误有 Callout + 重试路径。
- [ ] 文案：`Field` hint 只含格式/单位/特殊取值/生效前提四类（§7）；空态 description 只留可照做句或必须知道的前提，动作走 `action`（§8.2）；同一错误在一个页面只有一个出口（§8.3）。
- [ ] 键盘路径：Tab 可达全部交互、`focus-visible` 可见、Esc 关弹窗/抽屉、skip link 生效。
- [ ] 视口截图：1280px 与 390px 两档检查 gutter、rail 折叠、两列折叠、无横向溢出。
- [ ] 导航/滚动：URL 变化驱动视图、滚动位置按 URL 记忆、窗口本体不滚。
- [ ] 主题切换后（dark↔light）无失色区域；含画布则两主题各截一图。
- [ ] 更新本文档：新增 token/变体/例外已登记。

## 14. 历史冲突、待确认项和建议迁移顺序

### 历史冲突

**已裁决落地（2026-12-05 第一批，正文已更新为 `[已确认]`）**：

1. ~~`@cyber/theme` 三代失效调色板~~ → 已删除：`globals.css` 与 `tailwind-preset.ts` 移除，`tokens.ts` 收敛为 `Theme`/`ThemeContext`/`useTheme`，包 exports 只剩入口（`theme/package.json`、`theme/src/*`）。
2. ~~控件高度两套体系~~ → 全部基础控件读 `--zrcin-control`，Button 特殊尺寸用 `calc(± Npx)`（§5.4）。
3. ~~disabled 两档 + focus 四种写法~~ → disabled 统一 `opacity-40`；focus 落地两分法：Radix 菜单/列表项保留 `focus:bg-*` 高亮，其余 `focus-visible` ring，透明度收敛为 `/50`（Input/Textarea/Select/Tabs）与 `/60`（Button）。
4. ~~分隔线三色~~ → 全部 `bg-hairline`（`dropdown-menu.tsx`、`select.tsx`）。
5. ~~"成功"色分裂~~ → 通过态一律 `text-success`（`result-line.tsx` 已随组件退役删除，现状见 §6）。
6. ~~选中行 inset 阴影重复~~ → `.zrcin-selected` / `.zrcin-selected-info` 工具类，12 处手写全部换用（含 `console/ConsoleView.tsx`）。
7. ~~Boot 骨架尺寸漂移~~ → 对齐真实 shell（rail `216/228px`、移动条 `52px`，`App.tsx` Boot）。
8. ~~`cn()` 未适配 v4 自定义 token~~ → `extendTailwindMerge` 登记 + 复现测试 `web/tests/cn-merge.test.ts`。
9. ~~低于 11px 的文字~~ → 已裁决落地（2026-12-07，按 impeccable audit）：全部提到 11px（含图谱 legend 与 SideNav badge），无画布豁免；源码级回归测试 `web/tests/ui-conventions.test.ts` 锁定下限。
10. ~~裸 `animate-*` 散落~~ → 已裁决落地（2026-12-07）：`ConsoleView`、`Skeleton`、`StatusIndicator`、`Spinner` 六处补齐 `motion-safe:` 前缀，`ui-conventions.test.ts` 锁定。
11. ~~emoji 充当图标~~ → 已裁决落地（2026-12-07，按 impeccable craft-floor「Unicode/emoji 不得代图标体系」）：`ConsoleView`（📎✅❌✖✕）与 `GraphInspector`/`GraphNodePanel`（⚠）全部换成 lucide 图标，纯图标按钮补 `aria-label`；`ui-conventions.test.ts` 锁定。
12. ~~页头高度随内容漂移、副标题复述页面~~ → 已裁决落地（2026-12-07）：全站页头唯一高度 `pageHeaderMinHeight`（`Page.tsx:38`，`Page` / `PageSkeleton` / Boot 共用，回归测试 `web/tests/page-header.test.ts`）；`Page` 删除 `subtitle` / `headerClassName` 两个 prop——副标题里的计数迁页头 `meta`、说明文字直接删（§4.2），`GraphPanel` 不再压矮页头，`.zrcin-subtitle` 类删除；页头控件高度全部改由 `--zrcin-control(-sm)` 推导（登出走 `buttonVariants({ size: 'icon-sm' })`，图谱 meta 行、账本触发器、态势时间窗、终端节点选择器改 token）。
13. ~~表单提示混入机制解释与写法教学、同一错误多处出口~~ → 已裁决落地（2026-12-07）：`Field` hint 收敛为四类（格式与取值约束/单位/特殊取值含义/生效前提，§7），机制解释与教学文案删除（含 `lib/notify-fields.ts` 的通道字段提示）；设置页共享的 `settings.error` 收敛为页面级唯一 destructive 出口，面板内 6 份重复删除（§8.3，回归测试 `web/tests/settings-error.test.ts`）。
14. ~~空态描述复述机制与用途~~ → 已裁决落地（2026-12-07）：空态只回答「为什么是空的、下一步点哪里」（§8.2）——机制/写入者解释、用途预言、「实现由谁提供」类描述删除，下一步动作已有按钮的描述删，可照做句与必须知道的前提缩短保留；约 40 处 `<EmptyState>` 描述按此处置。
15. ~~字号档位缺口、半像素与档位外字号散落、组件库不走档位~~ → 已裁决落地（2026-12-07）：新增 `text-meta`（11/16 无字距，eyebrow 的无字距孪生档）、删零使用的 `text-body-lg`（§5.3）；76+ 处档位外/半像素字号归档；组件库零裸像素；应用层存量三档锁增长（按文件基线）+ 9 处 `zrcin-eyebrow…tracking-normal` 变通换 `text-meta`。防回流契约在 `web/tests/ui-conventions.test.ts`（白名单最小 11px / 档位外失败 / 组件库零裸像素 / 存量只能减）。
16. ~~已退役的页面名与内部状态名不进界面文案~~ → 已裁决落地（2026-12-07）：5 处「通信页 / 「通信」页」改「会话页」（`operator-instructions.ts` 下发入口、`GraphChatDock.tsx` 空态与按钮、`GraphToolbar.tsx` title、`Overview.tsx` 引导）；漏洞库 orphaned 徽章改「项目已删」并带 title 说明来源项目已删、条目保留在全局漏洞库（`views/Vulns.tsx` 列表与详情两处）。防回流契约：`web/tests/ui-conventions.test.ts` 源码扫描（剥注释后匹配两种变体）+ `web/tests/vulns-ui.test.ts` 渲染测试。

17. ~~与组件库重复的原生实现、kit 死代码~~ → 已裁决落地（2026-12-07）：`Button` 内建 `loading`/`loadingLabel`，30+ 处手拼 `Spinner`/`Loader2` 按钮与 `SubmitButton` 全部退役；`Badge` 根节点 `div`→`span`（修复按钮内非法嵌套），SideNav 计数、wake 芯片、「通用请求」「命中」与依据事实 id 芯片等手拼 pill 换 `Badge`；`GoalPresets` 与 `CommanderCard` 换 `DisclosureCard`（kit 补 `bodyID`/`title`）。kit 清理：`card/context-menu/tooltip/collapsible/separator/result-line/file-drop/theme-toggle` 八个零消费文件与 `@radix-ui/react-context-menu/react-separator/react-tooltip` 依赖删除。防回流：`web/tests/ui-conventions.test.ts` 扫描范围含 packages/ui。

18. ~~窄屏态势页星核消失、操作员提醒遮住底部统计~~ → 已裁决落地（2026-12-09，按 UI/UX Pro Max 响应式清单）：窄屏几何改由 `forgeGeometry(...)` 统一给出（`ForgeSituation.tsx`），不再读被 `display:none` 的设计画布舞台；375/390/768 竖屏实拍星核居中、无横向滚动。操作员提醒断点与窄屏判定对齐（`app.css`），提至页头下方。防回流：`situation-forge.test.ts` 两条几何契约 + `ui-conventions.test.ts` 断点断言。

19. ~~FORGE 皮肤把浮置卡片改成流内元素、图谱画布的 CSS 盒随位图尺寸膨胀~~ → 已裁决落地（2026-12-10）：皮肤不再给 `.zrcin-graph-panel/.filter/.toolbar/.timeline/.minimap > div` 写 `position: relative`（节点面板曾掉到画布下方 2310px 处、把图区撑成可滚动，搜索定位会把整张图顶上移 428px；`position: relative` 只留给栈内流式卡片）；`GraphCanvas` 画布补 `h-full w-full`（canvas 是替换元素，`inset-0` 不拉伸，dpr=1.75 时整图按 1.75 倍放大并被裁切）。防回流：`graph-stack-layout.test.ts` 一条皮肤定位契约、`fa3-graph-canvas-a11y.test.ts` 一条画布尺寸契约。

20. ~~同排卡片高度各一、底边参差~~ → 已裁决落地（2026-12-11，按 chris-skills 前端审查）：`Panel` 的 `section` 改为 `flex min-w-0 flex-col`，页头 `shrink-0`、正文 `min-h-0 flex-1`——卡片在拉伸轨道里等高、页脚可贴底，单卡页面（无自适应高度的父容器）不受影响。等高靠栅格轨道拉伸实现，不逐卡写死高度：概览「目标 / 阻塞原因」、运行趋势 / 事实构成、设置页四个 tabpanel（`@min-[70rem]` 两列）、访问与交接、资产页两栏都去掉了 `items-start`。图标线宽由 `svg.lucide { stroke-width: 1.5 }` 统一（261 个调用点不改），`ResourceGauge` 自画笔宽不受影响。实测（1440 视口）：设置 model 412/412、network 298/298、tools 1513/1513、ops 1234/1234，资产 834+320 两栏同高 628。

21. ~~`Field` 的 label 靠包裹控件实现，可访问名混入用户输入~~ → 已裁决落地（2026-12-11）：改为 `<div>` + `<label htmlFor>`，id 取控件自带 `id` 或 `useId()`，`aria-describedby` 合并控件原值与 hint/error。控件取**第一个元素子节点**而非「唯一子节点」——新建项目弹窗的每个字段还带一个手写错误行作第二子节点，早先的实现因此判定「不是元素」，label 无 `for`、输入框无 `id`（点击文字不聚焦，读屏器拿不到名字）。空字符串 id 同缺失处理。回归测试 `web/tests/field-label.test.ts`（单一控件 / 控件+错误行 / 自带 id 与描述三种形态）。

**未裁决（保留现状）**：

- **字号 ramp vs 裸 px**（§5.3）：1000+ 处 arbitrary 字号。约定：新代码一律 ramp/`.zrcin-*` 类，存量随触碰迁移，不做一次性改写。
- **Dialog/Sheet 成对漂移**（§6）：候选 ① Sheet 遮罩向 Dialog 对齐（`/60+blur-[2px]`）；② 保持现状并注释差异是侧滑轻量化的有意设计。影响小，优先级低。
- **阴影 6 档**（§5.4）：token 三档之外仍有 `shadow-lg/md/sm` 散落，候选收敛到 token 三档，优先级待定。
- **语义色变体集合不齐**（Badge/Callout/StatusIndicator/StatTile 各缺不同成员，§6）：推荐按"Badge 补 `ai`、Callout 补 `caution`、StatusIndicator 补 `caution/ai`"补齐，先补有真实需求的。
- **过程视图底部事件流条对已结束且成功的运行仍显示「N 次失败」**（`web/src/console/ProcessView.tsx` 的 `EventStream`）：条上的汇总按折叠流里 `ok:false` 的 `tool_summary` 计数，`done` 运行只要有过失败的工具调用就显示「N 次失败」（destructive），而同一页结论面板按结束类别给「已完成 · 有产出」——两套口径并列。master 既有（2026-12-14 按代码核对），非本支线引入；2026-12-16 过程视图重做（平铺行 + 按需展开）后按代码复核，冲突仍在（`EventStream` 的 summary 表，done 分支）。候选：`done` 的条改用结束类别或只报事件计数，失败的工具调用留给「只看失败」与工具行；待裁决。
- **普通链接手写 focus-visible 环，不走全局 outline**（§3）：§3 定的是 `focus-visible` 走 `app.css` 的全局 outline，只有改用 Radix ring 写法的控件自管；`web/src` 下 34 个文件共 66 处 `focus-visible:ring`，其中 33 个文件先写 `focus-visible:outline-none` 压掉全局 outline，普通链接也手写环（如 `components/MiniMarkdown.tsx:309,325` 的站内与外部链接）。master 既有（同数 34/66），非本支线引入。候选：链接类交还全局 outline，kit 控件按已裁决的 focus 两分法保留；存量随触碰迁移或一次性收敛，待裁决。

### 待确认项

1. **浅色主题的产品地位**：token 完整、可切换，但 `html` 默认 `color-scheme: dark`、`index.html` 固定 `class="dark"`、`theme-color` 固定暗色、浅色 `.zrcin-panel` 阴影是字面量（`app.css:383`）。2026-12-10 已接通大屏浅色仪表盘与纸面星核；浅色是否成为默认/一等公民仍需产品确认。
2. **`WelcomeTransition.tsx:14` 注释引用"UI 规范 §11.3"**，仓库内不存在该文档（本文档 §11.3 为本次新整理）。需确认该注释指向的历史文档是否应并入本文档。
3. ~~是否引入 web 字体~~ → 已裁决落地（2026-12-06，2026-12-10 扩展到全站与中文）：打包 JetBrains Mono latin 400/500/700/800、Noto Sans SC Variable 与 Syncopate latin 400/700（均 OFL，`@fontsource*`），sans 与 mono 都以它为首族、中文由打包的变体字承担，态势页不再经 Google Fonts 取字，见 §5.3。
4. **`GraphView.tsx:126-129` 注释"six of them are merged pages"与实际 5 个 GROUP_IDS 漂移**：属注释过时，修注释即可，但需确认是否有第 6 个合并页计划。
5. **z-index 层级表**：现状功能可解释但无 token（§5.4），是否引入 `--z-*` 待定。
6. **`ConfirmProvider` 并发 resolver 覆盖**：第二次 confirm 会让第一次 Promise 永不结算（`confirm-dialog.tsx:52-58`）；修复方案（队列化或拒绝）待定。
7. **缺 ErrorBoundary**：渲染异常直接白屏子树（§8.3）；是否在 shell/page 两级加边界待定。
8. **`Settings` 模型/账号 tab 无首屏骨架**：补骨架还是有意为之（避免表单闪动）待定。
9. ~~无障碍缺口清单~~ → 已裁决落地（2026-12-09）：§11.5 的五处全部补齐，`ui-conventions.test.ts` 锁定。
10. **`@cyber/ui` 包级 `typecheck` 失败**：两包 exports 指向从未构建的 `dist` 类型（`packages/*/package.json`），而 vite 以源码 alias 消费（§12），`pnpm typecheck` 在包目录下报 `Cannot find module '@cyber/theme'`（HEAD 上即如此，非本批引入）。候选：① tsconfig 加 paths 映射到 `../theme/src`；② 移除包级 typecheck/dist 出口，明确"仅源码消费"。
11. ~~资产页形态三段史~~ → 已裁决落地（2026-12-16）：星点画布（数据行被压成色点，操作员读不了服务/端口/URL）→ 按根资产分大卡（IP 与它的域名被服务端分组拆进两张卡，对应关系看不见，卡体过大）→ 现行「关系画布 + 侧栏清单」（§6 资产页条目）：画布只承载结构与解析边，数据行全部在清单逐行可读，`assets-graph-page.test.ts` 以「清单行仍渲染 URL 全文」的源码锁防止画布吞数据复发。

## 15. 本次审计证据索引

> 注：审计完成后工作树中有一个进行中的控制台统一重构（`views/Runs|Messages|Workers|StateCenter|RunCenter|ExternalActions|ProjectState|MessagesView` 并入 `web/src/console/ConsoleView.tsx`）。下表中相应页面路径以该重构完成后的实际文件为准。

| 主题 | 证据位置 |
|---|---|
| Token 真值与色板 | `web/src/app.css`（38-197 色板、199-238 圆角/字号/阴影、241-333 基础层、335-661 utilities、668-992 图谱容器） |
| 影子调色板 | 已于 2026-12-05 删除（`theme/src/globals.css`、`tailwind-preset.ts`；历史证据见 git 记录）。现行真值 `web/src/app.css` |
| 组件库全量 | `web/packages/ui/src/*`（button/input/select/checkbox/switch/field/chip/badge/callout/dialog/sheet/dropdown-menu/popover/tabs/disclosure-card/empty-state/spinner/skeleton/status-indicator/stat-tile/list-row/meter/toggle-group/scroll-area/confirm-dialog） |
| 外壳与骨架 | `web/src/App.tsx`、`views/GlobalShell.tsx`、`views/GraphView.tsx`、`components/ConsoleRail.tsx`、`components/SideNav.tsx`、`components/Page.tsx`、`components/PageSkeleton.tsx`、`components/TabBar.tsx`、`components/WorkspaceSidebar.tsx`、`components/Brand.tsx` |
| 导航与状态库 | `web/src/lib/navigation.ts`、`lib/hooks.ts`、`lib/api.ts`、`lib/view-memory.ts`、`lib/access.ts`、`lib/context.ts`、`lib/documents.ts` |
| 代表页面 | `views/Overview.tsx`、`views/Projects.tsx`、`views/Runs.tsx`、`views/Messages.tsx`、`views/Settings.tsx`、`views/Access.tsx`、`views/ProjectSettings.tsx`（项目壳分栏页，项目设置） |
| 画布与终端 | `web/src/graph/palette.ts`、`graph/use-palette.ts`、`graph/render.ts`、`components/NodeTerminal.tsx`、`components/graph/GraphPanel.tsx`、`GraphLegend.tsx`、`GraphCanvas.tsx` |
| 动效与无障碍 | `app.css:570-630`、`main.tsx:20-58`、`components/WelcomeTransition.tsx`、`components/OperatorAlerts.tsx` |
| 资源 | `web/index.html`、`web/public/zrcin-favicon.svg`、`web/public/zrcin-wordmark.svg` |
| 佐证 | `web/prototype/console.html`（token 与 app.css 一致）、`web/package.json`、`pnpm-workspace.yaml` |

---

## AI 后续执行约定

本节按 `AGENTS.md` 的协作底线执行：AI 编程助手是决策者，本文档提供的是事实、证据与停手线，不是逐步指令，也不设准入闸门。规则约束的是结果（可搜索验证的清单），不规定路径。

1. 开始 UI 任务前先阅读本文档。`[已确认]` 规则是已验证的现场事实，优先取用；与现场冲突时可换路，但结果必须仍满足 §13 验收清单。
2. 新建组件前先搜索现有能力（`web/packages/ui/src/index.ts` 的导出、`web/src/components/` 的既有组件、代表页面的同类结构）：有现成就复用或扩展现有 variant，不重复造轮子；同类情况用同一套规则处理，不为单次情况追加特判样式或局部兜底。
3. 遇到 `[历史冲突]` 或 `[待确认]` 时不上报猜测的结论：列出证据位置与候选方案，由人裁决；裁决落地时优先修数据结构与契约（token、variant、组件 API，让非法状态无法表达），而不是为单个页面打补丁。
4. 例外登记是计划与痕迹：新需求确实需要偏离规则时，写明原因与影响范围并同步更新本文档（例外必须登记在 §3 / §11.3），偏离本身不经过额外批准手续，但要可追溯、可验证。
5. 完成后按 §13 验收清单自检（视口、状态、键盘路径、一致性搜索），在汇报中附清单结果；UI 行为修复按 `AGENTS.md` 配一条复现测试。
