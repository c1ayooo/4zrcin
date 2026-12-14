# 报告评测命令（zrcin-report-eval）

改报告体例前后对同一组固定合成样本各跑一次真实生成，再比较两份记录。判定逻辑在 4zreport 的 `eval` 包（六个内嵌样本、指标、比较规则）；本命令只负责把样本灌进一个实例、等真实报告生成、取回评测并渲染比较文本。需要真实模型的前后对比放在外壳、带环境变量才跑（docs/03-capability-modules.md 第 2 节）。

**受限形态**：本树的报告生成是内核报告（`internal/report`，见 `internal/skills/assets/zrcin-report/SKILL.md`）——汇总账本快照、合并重复条目，不按事实的十段剖面逐字填槽，也不写等级。评测的内置规则（必含段、每节行数）因此退为**格式与引用层检查**：结构类指标（findings.json 形状、证据引用可解析、核验记录逐字转写）仍然成立，逐段模板类指标大多会点名不过——那是这台生成器与规则的差距，由记录如实呈现，语义判断最终在人工审阅四维里。`--policy-file` 可以换成当前生成器实际遵守的规则再评。

## 评测实例（先起一个隔离实例）

评测命令指向的实例**必须以评测模式启动**，且不能是你的真实实例——灌入的是合成事实（vuln 类、派生来源，会进入这台实例的漏洞库）、触发的是真实模型调用（花这台实例配置的模型额度）。用独立端口、一次性数据目录和一份一次性的 harness 配置，从构建过的工作副本启动（`bin/` 下要有 `zrcin` 与 `cyber-harness`，跑一次完整 gate 即有）：

```sh
EVAL=/tmp/zrcin-report-eval            # 一次性目录
./bin/zrcin --data "$EVAL/data" --addr 127.0.0.1:18090 \
  --harness-config "$EVAL/cyber.yaml" --host-addr 127.0.0.1:28766 --report-eval
```

- `--report-eval`（默认关）只决定两个接口挂不挂：`POST /p/<项目>/api/eval/seed` 与 `POST /p/<项目>/api/eval/report`（挂载在 `internal/api/product_routes.go`，处理在 `internal/api/eval_seed.go`）。关着时这两条路由是 404——指错实例的命令第一次请求就停下，不会灌进真实数据、不会花真实模型额度、更不会碰到 IM 通道。decider、通知、漏洞库在评测实例上照常（它们的行为不因开关改变），但实例是一次性的，数据目录删掉即全部消失。
- `--harness-config` 不能省：不带它时实例用的是 `~/.cyber/cyber.yaml`，控制台「设置」页会直接读写那份文件。模型与密钥写在一次性的那份里，评测实例因此不碰真实配置。
- `--host-addr` 让评测实例的本机 harness 不占真实实例的 18766。

## 用法

```sh
export ZRCIN_EVAL_BASE_URL=http://127.0.0.1:18090
export ZRCIN_EVAL_TOKEN=<评测实例操作员的会话 JWT，登录后取得>

go run ./cmd/zrcin-report-eval list                            # 列出六个样本
go run ./cmd/zrcin-report-eval run --label before --out ./re-before   # 改体例前
go run ./cmd/zrcin-report-eval run --label after  --out ./re-after     # 改体例后
go run ./cmd/zrcin-report-eval compare --before ./re-before --after ./re-after
```

- **闸门**：`run` 在两个环境变量缺任一时打印原因并以非零退出，一个请求都不发（连探测也没有）。token 是评测实例操作员的会话 JWT，`Authorization: Bearer` 头（`cmd/zrcin/auth.go` 的 bearer 形态就是给脚本用的）。`list` 与 `compare` 纯本地，不需要变量。seed 或触发返回 404 时命令立刻停止（错误文案点名 `--report-eval`），不会回落到生产触发接口——生产接口的自动发布路径会把报告推到真实 IM 通道。
- `run` 的参数：`--samples`（逗号分隔，缺省六个全跑）、`--policy-file`（覆盖内置写作规则）、`--timeout`（单例等待上限，默认 10m）、`--keep-project`（保留临时项目调试）。
- `compare` 在对照不完整时退出码非零，文本仍原样列出 Complete 与 Limitations。

## 流程（每例）

只有建项目与删项目是实例级接口（`/api/projects`）；其余都是项目接口，路径在 `/p/<项目>/api/…` 下——命令在拿到项目 id 之后才调它们。实例级的 `/api` 对项目接口一律回 404。

1. `POST /api/projects` 建临时项目（名称带 `report-eval-` 前缀，`start:false`——不跑任何轮次）。
2. 项目文档：起点/终点随创建写入，内置约束经 `PUT /p/<项目>/api/documents/constraints`（revision 0）。
3. 样本灌入：`POST /p/<项目>/api/eval/seed`（操作员专用），一个样本一次调用——合成意图收口、证据走保全链（`evidence.Preserve` + 证据入账）、事实以 `Origin=derived` 登记（合成语料，不是执行者声明；带等级与十段剖面，证据下标由剖面步骤的引用推导）、复核记录逐字转写（同操作员判定页的落账调用）。
4. 对账：seed 响应带每条事实的 id 与灌入时断言版本，命令按 `GET /p/<项目>/api/facts` 逐条核对——缺哪条、哪条断言版本对不上都点名失败并清理临时项目（只数条数会把「灌了但内容被改」静默放进报告）。
5. 触发：`POST /p/<项目>/api/eval/report`（评测专用，走 `Generator.StartEvalReport`——登记在「暂停不取消」通道上，`OnAutoReady` 永不调用，所以**不用 `push:true`、绝不发布**：自动入口的落盘发布会把合成报告推到真实 IM 通道）。触发响应给的是运行号；报告有自己的编号（`rp_…`），与运行号（`r_…`）不同，两者只在报告列表 `GET /p/<项目>/api/reports` 里相遇（列表行带 `run_id`）——命令按运行号在列表里找报告，再按报告编号取文件，不拿运行号当报告号用。随后轮询列表：运行行先于 `report.json` 落盘，列表里还没有这份报告时先查 `GET /p/<项目>/api/runs`——运行还在跑就继续等，运行已结束而没有报告（取消、失败）按该例失败处理并带上运行的结束原因。报告状态是封闭集合：`ready` 成功；`draft` 还在生成，继续等；`incomplete`/`stale` 立即按该例失败处理并点名状态；不在集合里的状态是漂移，同样立即失败。
6. 取回：`index.md`、`findings.json`、`snapshot.json` 经 `GET /p/<项目>/api/reports/{id}/file`（`{id}` 是报告自己的编号），落输出目录后 `eval.ParseReport` + `eval.Evaluate`。
7. 删除临时项目（`DELETE /api/projects/{id}?confirm=<id>`；失败只警告，`--keep-project` 保留）。

**一例失败且项目被暂停时的停发**：触发（第 5 步）与发起前都会看项目的暂停种类——项目停在模型故障（`provider_fault`）或运行窗口关闭（`run_window`）时，`eval/report` 回 409 并点名暂停种类，`run` 也不再发剩余样本：剩余每例记 `Failure`（「项目已暂停（<种类>），未执行」）、无产出来源，`run` 照常打印「失败 N 例」并以非零退出，记录仍写出。停发判定读项目面已有的 board 状态，不加接口；操作员暂停与待命不停发。

## 记录与比较

`run.json` 就是 `eval.Run` 的 JSON：Label、Model、PolicySummary、每例的产出来源（成功产出报告时为 model，失败例为空）、每例观测到的模型（Model，取自该例运行行的结算——`internal/report/report.go` 的 recordRun 把 observe 到的模型写回运行行）、index 与 findings 的 SHA-256、样本摘要（SampleDigest）、指标、人工审阅。run 级 Model 只在每例模型全部非空且一致时取那一个，否则留空。审阅模板在 `<out>/reviews/<样本>.json`：run 只往还不存在的文件里写空模板，人工填四维（0/1/2）后 `compare` 自动读入；同一 `--out` 目录重跑时，已填写的审阅逐字保留并在 run 输出里点名份数——重跑不抹人工填写。

`compare` 输出给人读的文本：顶部原样列出 `Complete` 与 `Limitations`，逐例只列两侧未通过的指标与说明。它不下「变好了」的结论——判定是人的事（eval.Compare 无结论字段，命令不添加）；Complete=false 时退出码 3。

内置写作规则（`cmd/zrcin-report-eval/policy.go`）是评测自己的评分手册：十段骨架的必含段与每节 200 行上限。本树的报告生成是内核报告、不按骨架逐字填槽（见上文受限形态），所以这份规则在本树上以格式与引用层检查生效；`--policy-file` 可临时覆盖。

## 样本剖面与逐字槽位

样本事实带等级（`severity` 与 `severity_note`）与十段剖面（`profile`，键与外壳账本的 `VulnDetails` 一致），是报告骨架逐字槽位的真值来源；剖面缺核心槽位、步骤缺标题或请求块、步骤引用解析不到样本证据、有证据没被任何步骤引用，`Load` 即拒绝——样本不合格是语料问题，不静默降级。种子通道（第 3 步）把三样原样传给灌入接口；事实的证据下标由剖面步骤的引用推导，灌入接口按声明通道同一套结构校验（`ledger.VulnProfileReason`）把关，不合法整包拒绝。审阅指引（guide 的 `must_preserve`）带四项通用检查：十段齐（没有的段如实不写）、逐字槽位逐字、概况计数与事实等级分解一致、正文为简体中文且报文命令保持原文——先改体例后改样本等于裸奔，两者必须同批完成，语料测试钉住这一条。

## 已知限制

- **真实模型路径没有测试**：命令的测试走按真实路由与响应形状写的 httptest 假实例；从建项目、灌入、触发到「运行结束而无报告」的收尾，对一台无模型配置的隔离实例冒烟过（运行在模型调用处失败）。带模型的真实生成只在人手上跑。
- **评测结论只对体例改动的回归负责**：样本是离线合成材料、不连真实目标，报告质量与真实渗透报告有差距；指标是格式与引用层检查，语义判断在人工审阅四维里。本树的生成器不按剖面逐字填槽（受限形态），模板类指标的落点见该节。
- 事实灌入的操作员接口（`POST /p/<项目>/api/eval/seed`）由接口测试覆盖，另在隔离实例上冒烟过一次；seed 不校验样本与某项目的历史关系，重复灌入同一样本会重复落事实（命令每次都用新临时项目，正常流程不触发）。灌入的事实是 vuln 类、派生来源，会进入这台一次性实例的漏洞库——真实实例的漏洞库「活得比项目久」（the library outlives the project），删临时项目带不走，所以评测实例必须是隔离的。
- **灌入走同一条 OnFact 链**：vuln 事实经 recordVuln 更新漏洞库条目；实例配了含 `vuln_recorded` 的通知通道时会发通知——复核转写的那次 Upsert 不是首次申报（firstSeen=false），不会重复推送。host/service 类的样本标题不可解析为资产实体，资产镜像按既定口径跳过（计数进实例日志）——不产生资产，也不报错。
- 评测接口（`POST /p/<项目>/api/eval/seed`、`POST /p/<项目>/api/eval/report`）只在 `--report-eval` 模式下存在；落盘开始后的灌入失败（I/O、store）会留下合成意图，由临时项目删除收尾。
- 某例生成失败只记该例，其余照跑：该例的记录不带产出来源声明，失败原因写进 `Failure`；`run` 结束时打印「失败 N 例」，N 大于 0 就以非零退出（记录仍然写出），`compare` 把它列为「未产出报告：<原因>」。
