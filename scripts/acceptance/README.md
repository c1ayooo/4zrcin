# 隔离验收与维护脚本

本目录提供界面与演示目标的本地维护工具。基础检查见[贡献指南](../../CONTRIBUTING.md)，验证边界见[核心架构](../../docs/01-architecture.md)。所有验证使用临时目录、虚构目标和假凭据，不读取或改写正在使用的项目。

## 日常回归

基础检查（gate、Go 与前端测试、文档链接检查）只有一份实现，见[贡献指南](../../CONTRIBUTING.md#开发环境与检查)。前端测试包含真实 React 组件的状态回归，不需要 Chrome、运行中的控制面或外部模型。

## 浏览器界面检查

浏览器脚本需要本机 Chrome，用 `ZRCIN_CHROME` 指定可执行文件（脚本里的默认路径是 Windows 上的 Chrome）。先构建前端，再从仓库根目录运行，例如：

```bash
pnpm --dir web build
node scripts/acceptance/projects-ui.cjs
node scripts/acceptance/console-gallery.cjs
```

截图和结果写入 `.build/ui-qa/`，不入库。各脚本检查什么以它开头的注释为准：

| 脚本 | 对象 |
| --- | --- |
| `access-ui.cjs` | 访问与交接页；`ZRCIN_ACCESS_WEB` 可替换构建产物目录 |
| `attention-ui.cjs` | 指挥官的待办原因、误点继续后的暂停收口与证据不足反馈 |
| `chat-ui.cjs` | 操作员的下发入口与统一下发框 |
| `console-gallery.cjs` | 用合成响应渲染各界面截图；`--web <目录>` 可替换构建产物目录 |
| `conversation-ui.cjs` | 回环 fixture 服务上的对话布局与原生 SSE |
| `focus-context-ui.cjs` | 意图上下文编辑、事实断言详情、图谱关系与运行证据；`ZRCIN_FOCUS_WEB` 可替换构建产物目录 |
| `instructions-ui.cjs` | 持续指令；`ZRCIN_INSTRUCTIONS_WEB` 可替换构建产物目录 |
| `kb-traffic-ui.cjs` | 世界知识、战场知识与 HTTP 流量页 |
| `messages-ui.cjs`、`nav-ui.cjs` | 通信页与项目导航栏 |
| `projects-ui.cjs` | 项目列表与删除；`ZRCIN_PROJECTS_WEB` 可替换构建产物目录 |
| `settings-ui.cjs` | 设置页；`ZRCIN_SETTINGS_WEB` 可替换构建产物目录 |
| `upgrade-ui.cjs` | 诊断中的交接压力、目标编辑器、第二个 scan 节点的绑定与默认选择、节点接入说明、工具结果卡、滚动位置恢复与窄屏布局 |

`messages-ui.cjs` 与 `nav-ui.cjs` 读取 `.build/ui-qa/messages-fixture`，该目录不入库，公开 checkout 上不能直接运行。

有几份脚本按运行页改版前的界面写就，没有随改版更新，能否对当前构建通过没有重新验收：

- `messages-ui.cjs` 针对的通信页在当前构建里不存在，`?view=messages` 跳到运行页。
- `nav-ui.cjs` 断言 12 个导航项，项目内导航现在是 11 项。
- `settings-ui.cjs` 针对已移除的单连接模型表单与设置页里的「项目设置」分栏；模型连接现在是账号链，项目设置是项目壳的独立页。
- `chat-ui.cjs` 假定统一下发框在通信页，下发框现在在概览页。
- `focus-context-ui.cjs` 针对的焦点面板不被任何页面引用。
- `upgrade-ui.cjs` 含针对通信页的检查（发件人、收件人与群发）。
- `runs-ui.cjs` 依赖的预览代理现在位于本目录的 `preview-proxy.mjs`。

离线界面检查不证明服务端行为或模型效果。不要把真实项目抓取结果作为公开 fixture 提交。

## 预览代理

`preview-proxy.mjs` 提供已构建的 `internal/web/static`，把 `/api/`、`/p/<项目>/api`、`/login`、`/logout` 与 `/healthz` 转发到运行中的控制面，其余路径回控制台单页。它自己不写 `data/`、不启动模型，只转发浏览器发出的请求。

```bash
node scripts/acceptance/preview-proxy.mjs
```

`ZRCIN_CONSOLE_URL` 指定控制面地址（默认 `http://127.0.0.1:8080`），`ZRCIN_PREVIEW_PORT` 指定监听端口（默认 5173）。

## 真实 harness 适配验证

从独立 fork 构建 `cyber-harness` 和 `cyber-scan` 后，可显式启用集成测试：

```bash
export ZRCIN_HARNESS_BIN="$PWD/bin/cyber-harness"
export ZRCIN_SCAN_BIN="$PWD/bin/cyber-scan"
go test ./internal/api ./internal/host ./internal/node ./cmd/zrcin -run 'Harness|SplitHost|NativeMultiScan|ProbeTrackedSession' -count=1 -v
```

测试使用临时项目、本地假模型网关和受控 fixture，启动测试宿主并在退出时停止它。`-run` 覆盖四组用例：宿主与节点适配（`Harness*`，含压缩边界、交接回执、续接/改派与长链 e2e）、拆分宿主恢复（`SplitHost`）、多节点扫描派发（`NativeMultiScan`）与会话时间线重附着（`ProbeTrackedSession`，`internal/api/reattach_integration_test.go`）。它们验证 Skill 展开、协议和宿主适配，不证明实际漏洞发现能力。未设置这两个变量时相关测试跳过。

## 演示目标

`target.py` 是含预置缺陷的虚构站点，仅供本机隔离验收。它默认监听 `0.0.0.0:18099`，本机验收时显式绑定回环地址：

```bash
ZRCIN_TARGET_HOST=127.0.0.1 python scripts/acceptance/target.py
```

`ZRCIN_TARGET_PORT` 改端口。真实模型实验必须使用独立控制面端口、全新数据目录及专用模型配置，明确授权范围后由操作员启动。固定样本的结果不能推广为真实业务覆盖率；比较协作策略时应保持模型、初始数据与资源条件一致，并记录独立复现、漏测、耗时、token 和人工介入。
