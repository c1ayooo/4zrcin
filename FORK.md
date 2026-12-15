# 内核来源与分叉纪律

本仓库的控制面是 [kksty/saker](https://github.com/kksty/saker) 在
`1682e195ca454441b51456edd5433f978f8e297d` 上的内核，经身份改名后拷入，外加上
4zrcin 自己的产品代码。引擎是另一套分叉：[kksty/cyber-harness](https://github.com/kksty/cyber-harness)
的 `saker/fixes` 分支加十一个登记过的补丁（35–45），发布在
[c1ayooo/cyber-harness](https://github.com/c1ayooo/cyber-harness)，构成与纪律见它自己的
`FORK.md`。

这份文件回答三件事：哪些文件是内核、内核文件可以带什么、以及怎么改和怎么升级上游。
逐文件的登记在 [`fork/kernel-hooks.txt`](fork/kernel-hooks.txt)，本文件不重复那份清单。

## 1. 哪些是内核文件

内核来源的文件是这几处的全部：`cmd/`、`internal/`、`scripts/`，以及根目录的
`go.mod`、`Makefile`、`package.json`、`pnpm-workspace.yaml`、`run.sh`、`run.ps1`、
`.gitignore`、`.gitattributes`、`.gitleaks.toml`、`LICENSE`。

- **内核文件**：上面几处里，上游也有同一个路径的文件。路径的改名规则与内容相同
  （`cmd/saker` → `cmd/zrcin`，`saker-report` → `zrcin-report`）。
- **自有文件**：上面几处里上游没有的文件，是产品代码。产品逻辑写在这里；一个内核包
  里的产品代码放在同一个包的自有文件里（`auth.go` 的账号实现在
  `auth_accounts.go`，`hub.go` 的接口处理在 `*_api.go`）。
- 其余目录（`web/`、`docs/`、`.github/`、`fork/`）与根目录的文档不是内核来源，
  不参与比对。

上游的 `internal/web/static` 不比对：前端是本仓自己的。

## 2. 身份改名

拷入时对上游内容做了一组机械替换，漂移检查比较前对上游做同一组：

| 上游 | 本仓 |
|---|---|
| `github.com/kksty/saker` | `github.com/c1ayooo/4zrcin` |
| `SAKER_`、`SAKER-` | `ZRCIN_`、`ZRCIN-` |
| 词首的 `Saker` 后接字母、数字、`_`、`-` | `Zrcin` |
| 独立的 `Saker` | `4zrcin` |
| 其余 `Saker`、`saker` | `Zrcin`、`zrcin` |

两处例外是刻意的：

- **线上契约不改名**。`type.googleapis.com/saker.WorkDir`、`saker.RunGoal`、
  `saker.ToolEnv` 是与 harness 进程互相匹配的类型名，改名会让已存的消息全部失效。
- **外部专名不是产品名**。机械替换会把 `kksty/saker`、`saker/fixes` 这类指向
  上游的名字也改掉；凡是要写上游名字的地方（来源注解、升级说明），写成上游的原名，
  作为登记过的钩子保留。今天是 `internal/aop/workdir.go`、
  `internal/ioa/v1_conformance_test.go`、`internal/buildinfo/vendoredsource.go` 与
  `internal/aop/pb/README.md`、`internal/ioa/protocol/README.md`。

比较忽略 CRLF 与 gofmt 差异：换行符和格式化不同不算漂移。

## 3. 内核文件可以带什么

1. **只带登记过的钩子**。一个内核文件与改名后的上游不同，就必须在
   `fork/kernel-hooks.txt` 有一条 `hook` 记录，写明它当前内容的摘要和原因。摘要覆盖
   整个文件对，所以在已有钩子旁边再改一行内核代码，同样会失败。
2. **每一处改动都带 `4z` 注释**。钩子的 Go 文件里，相邻三行以内的改动算一处，每处
   至少有一行新增内容含 `4z`：读内核源码的人能直接看出哪些行是产品的，纯删除处
   留一行 `4z` 注释说明删了什么、去了哪里。`grep -rn "4z" cmd internal` 就是全部钩子。
3. **产品逻辑不写进内核文件**。能在自有文件里实现的都放自有文件，内核文件里只留
   一行调用、一个字段或一条路由。一个内核函数需要换掉实现时，保留内核的函数名与
   调用点，实现放进自有文件。
4. **不丢上游行为**。重建一个内核文件时，上游每一行被删掉的代码要么由产品代码
   接管，要么随带：`cmd/zrcin/auth.go` 换成账号登录时就曾把上游强制的
   `CYBER_EXCLUDE_TOOLS=benchmark` 排除（harness 的 benchmark 角色不进任何会话）
   连同它的测试一起丢了，后来按上游重建才找回。拿不准时对照上游原文看被删掉的行。
5. **没带过来的上游文件登记为 `absent`**，写明原因。文件回到上游原文时删除它的
   `hook` 记录；补带一个 `absent` 文件时删除它的 `absent` 记录。
6. **vendored 协议代码不手改**。控制面不 import harness 的 Go 模块，协议包是从
   harness 同步来的副本。内核自带的那几个由上游的表管理；产品多读的六个
   （Hub 状态、scan job、裁决事件库等）加在同一张表里
   （`internal/buildinfo/aopproto.go` 的钩子）。同步与检查用
   `go run ./cmd/zrcin-gate -sync-aop-protos`、`-sync-vendored-sources`。

## 4. 改一个钩子

```sh
# 1. 改内核文件：改动处加 4z 注释，产品逻辑放进同包的自有文件
# 2. 看检查怎么说
go run ./cmd/zrcin-gate -check-fork-drift
#    钩子内容与登记不一致（现在是 <新摘要>，登记 <旧摘要>）
# 3. 把新摘要写进 fork/kernel-hooks.txt，必要时改原因
# 4. 跑受影响的包
go test ./internal/<包>/
```

`-list` 打印当前代码对应的整份登记（每个有差异文件的摘要、没带过来的文件、还没有
标记的改动），不给结论。新钩子先看它打印的 `+行数 −行数`：行数很大说明产品逻辑
写进了内核文件，先考虑挪出去。

检查需要一份上游内核的检出（见第 6 节）。没有检出时它记 skip、不失败：构建和
运行都不需要上游。gate 的第 8 步就是这项检查，`scripts/check-fork-drift.sh` 与
`.ps1` 是它的薄入口。

## 5. 升级上游内核

1. 把上游检出移到新提交：`git -C ../saker checkout <新提交>`。
2. 先看新上游带来了什么，再动本仓：把 `fork/kernel-hooks.txt` 里的提交改成新
   提交，运行 `-list`。此时每个钩子文件都报摘要不一致——那是新上游与旧钩子的差。
3. 逐文件处理：
   - 没有钩子的内核文件：直接用新上游改名后的内容覆盖。
   - 有钩子的文件：以新上游为底重放第 3 节的钩子（每处改动重新加 `4z` 注释），
     不在旧文件上合并。上游改了同一个函数时，先读上游的新行为，再决定钩子还
     成不成立。
   - 自有文件：保留。新上游多出一个同名文件时，按第 3 节第 3 条重新安放。
   - `absent` 文件：上游改了它就重新判断要不要带。
4. 同步 vendored 协议：`-sync-aop-protos`、`-sync-vendored-sources`，然后按
   `internal/ioa/v1_conformance_test.go` 更新接受/拒绝表。
5. 用 `-list` 的输出重写 `fork/kernel-hooks.txt` 的摘要，逐条复核原因。
6. 跑完整 gate。账本 schema 变了的话同步 `internal/store/store.go` 的钩子与
   `docs/01-architecture.md` 第 9 节。

## 6. 上游检出

漂移检查对照 `../saker`，依次是 `-upstream-dir` 参数、`KERNEL_UPSTREAM_DIR`、
`.build/upstream-src`、同级的 `../saker`。检出必须正好在登记的提交上，且内核文件没
有本地改动；否则检查失败并说明是哪一种，不会拿一份走样的检出当基准。

```sh
git clone https://github.com/kksty/saker.git ../saker
git -C ../saker checkout 1682e195ca454441b51456edd5433f978f8e297d
```

上游仓库如果不可访问，任何保留着这个提交的镜像都可以：把登记里的 `upstream` 行
改成镜像的 `owner/repo` 即可，模块路径与提交不变。

## 7. 几处需要知道的钩子

登记文件里的原因都是一行。这几处背后各有一段判断：

- **`cmd/zrcin/auth.go`、`auth_limit_test.go` 等的账号改动**。内核用单一操作员令牌
  把门；本仓换成账号 + JWT 会话。门本身（凭据检查、路由可见性、harness 会话面）
  仍是内核的，账号相关的新函数在 `auth_accounts.go`、`auth_pages.go`、
  `instance_secret.go`。
- **`cmd/zrcin/runtime_config.go` 的第三份 harness 文档**。`cyber-audit` 的严格
  解析器拒绝带产品段（`mcp`、`ioa.client` 等）的 scan 文档，所以 audit 进程读一份
  只含模型连接的文档，并把数据目录固定到实例的 `.cyber`。`nodes.SetLLM` 因此传
  audit 参数而不是 scan 参数：这只影响 `nodes.json` 里显式配置的 audit 节点。
  复现测试是 `TestRuntimeHarnessArgsAuditDocument`，用真实二进制的解析器验证的
  是 `TestRuntimeHarnessConfigStrictParserAudit`（设 `ZRCIN_AUDIT_BIN`）。
- **`internal/store/store.go` 的 schema 20**。产品行类型（WebShell、scan job、范围
  规则、出口代理、复测台账）让账本多出上游读不懂的行，所以读写都只认 20，上游的 18、
  前一代产品的 22 与只带前四类产品行的 19 一律拒绝。
- **`cmd/zrcin/hub.go`、`main.go`**。装配文件：产品的引擎、账本与路由都在这里挂上
  内核。这两个文件的钩子最多，每处只有一行调用，实现在同级的自有文件里。
- **`internal/web/web.go` 与 `absent` 的 `hub_wall_test.go`**。内核的只读大屏页
  （`/wall`）没有带过来，前端里也没有这个页面。
- **`internal/api/testdata/prompt-golden/dispatch-and-commander.json`**。提示词正文
  只差身份改名，文件里的哈希按改名后的文本重算过。
- **`internal/buildinfo/aopproto.go`**。vendored 表多六个包，供 Hub 状态页、scan job
  与裁决事件库读取。
- **`scripts/acceptance/` 下的几份界面验收脚本**。它们对着本仓的前端，上游的同名
  脚本对着上游自己的前端。

## 8. 许可

内核来自 `kksty/saker`，AGPL-3.0，与本仓同一许可；署名见 [NOTICE](NOTICE)。
