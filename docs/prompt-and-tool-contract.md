# 工具契约与提示词声明规范

面向 4zrcin / cyber-harness / 4zops / 4zwebshell 的提示词作者与工具作者。
结论一句话：**工具契约写在 Go 类型里，提示词只写判断规则。参数表在提示词里出现第二次，就是第二个真值来源。**

本文所有行为均以当前代码为准，引用的文件路径与常量可直接核对。

---

## 1. 两个真值来源，职责不能混

| 内容 | 唯一声明位置 | 模型怎么拿到 |
| --- | --- | --- |
| 工具名、描述、参数名、类型、约束、默认值语义 | Go：`coretool.Def` + args struct tag | 模型 API 的 `tools` 字段（function 定义），`InputSchema` 是完整 JSON Schema |
| 何时用哪个工具、成功判据、停手线、失败后怎么改 | 提示词的自定义段落 | 系统提示词 |

补齐两条事实，避免误判：

- 提示词里那段 `## Available Tools` 只渲染 **name + description**，不含参数（`exts/prompt/defaults.go:116 RenderTools`）。
- **运行时不校验参数 JSON Schema**。`validator` / `jsonschema.Validate` 在全仓零命中；语义校验在工具内部或协议库（如 4zops 的「校验只有一份，在 ops/」）。

---

## 2. 工具侧规范（输入）

### 2.1 接口只有四个方法

`core/tool/interface.go`：

```go
type Tool interface {
    Name() string
    Description() string
    Definition() *aop.ToolDefinition
    Execute(ctx context.Context, arguments string) (*aop.ToolResult, error)
}
```

`arguments` 是原始 JSON 字符串，工具自己解。

### 2.2 定义由类型反射生成

`core/tool/schema.go`：

```go
func SchemaOf(proto any) *jsonschema.Schema      // invopop/jsonschema 反射，去掉 version/ID/$defs
func Def(name, description string, argsProto any) *aop.ToolDefinition  // Type = "function"
func ParseArgs[T any](arguments string) (T, error)
```

**禁止手写 JSON Schema 字符串。** 参数结构体是唯一来源。

### 2.3 参数结构体的写法

```go
type ProbeArgs struct {
    Target  string `json:"target" jsonschema:"description=Target host or URL."`
    Timeout int    `json:"timeout,omitempty" jsonschema:"minimum=0,description=Seconds. Omit = default 120s; explicit 0 = unlimited."`
    Depth   int    `json:"depth,omitempty" jsonschema:"minimum=1,maximum=5,description=Crawl depth. Default 2."`
}
```

规则：

- 字段级 `description` 写**语义**，不是复述字段名。默认值、单位、边界必须写明。
- 「省略」与「显式零值」语义不同时，用自定义 `UnmarshalJSON` 表达差异，不靠文档解释。范例：`tools/terminal/bash.go` 的 `BashArgs.Timeout` —— 省略走默认 600s，显式 `0` 表示无限。
- 只有真的需要区分时才这么写；能用零值语义覆盖就不加。

### 2.4 Description 写四段

工具描述是模型选择工具的唯一依据，固定四段，缺一段就补：

```
<一句话做什么>
When to use: <什么条件下选它>
When not to use: <什么情况别选它，或先做别的>
Returns: <输出形态 + 预算边界>
```

实例（bash 工具的口径）：

```
Execute a shell command or pseudo-command.
When to use: you need filesystem, network or process state on the target.
When not to use: a dedicated tool already covers the operation (scan/gogo/tmux).
Returns: one text block with merged stdout/stderr; output above 64KiB is head/tail truncated.
```

### 2.5 不得写进描述的内容

- 授权来源、范围解释、「哪些不算授权」——授权原文由产品逐字带入，工具描述不解释。
- 「必须依次调用 X 再做 Y」这种流程编排——那是提示词或扩展的职责，工具只描述自身能力。

### 2.6 只给操作者的命令用结构标记，不用提示词

不该被模型 shell 调到的命令（例如控制面已判过范围的 `ops`）不在描述里写「仅供操作者」——命令注册表没有调用者角色字段，靠 `core/tool/operator.go` 的上下文标记：`RunCommand` 处理器用 `WithOperatorCommand` 包住直接命令的 ctx，命令实现用 `IsOperatorCommand` 判定；标记是私有 context key，模型工具调用永远不带它。这类命令同时从 Bash 的命令发现里隐藏（`HiddenCommands`）。

---

## 3. 工具侧规范（输出）

### 3.1 结果只有一个结构

`aop/content.pb.go`：

```go
type ToolResult struct {
    CallId     string
    Output     []*Content   // text / media 块
    IsError    bool
    Name       string
    DurationMs uint64
    Terminate  bool
}
```

### 3.2 只用三个构造器

`core/tool/result.go`：

```go
func TextResult(s string) *aop.ToolResult      // Output = [text]
func ErrorResult(msg string) *aop.ToolResult   // IsError = true
func TerminateResult(s string) *aop.ToolResult // Terminate = true
```

硬规则：

- **错误走 `ErrorResult`，不要把 Go error 穿过边界。** `agent/loop.go` 里 `err` 只写日志，再交给 `toolhooks.Feedback` 统一转成结果；模型看到的永远是结果对象。
- 二进制、图片走 `Content` 的 media 块，与文本共存；`ResultHasImages` / `ResultHasMedia` 单独判定，不要 base64 塞进文本。
- 不要自己拼 `&aop.ToolResult{...}`，除非需要 media 或 `Terminate`。

### 3.3 结构化输出不是默认项

现状：`tools/` 下直接 `json.Marshal` 54 处、`TextResult` 12 处 —— **输出形态由各工具自定，没有统一结构化约定**。

决定口径：

- 输出给人或模型读 → 文本，段落清晰即可。
- 输出要被程序消费（意图登记、资产入库、账本事实）→ 显式定义 JSON 契约，配复现测试，并在描述里写明字段。不能靠提示词要求「请返回 JSON」。

### 3.4 边界自动做的两件事

`core/tool/tool_call.go` 的 `ExecuteToolRequest` 在返回前统一处理（预算常量在 `core/tool/tool_result_budget.go`）：

1. `SanitizeResultUTF8` —— 清掉非法字节，保护协议边界。
2. `boundToolResultOutput` —— 单条结果内联文本上限 **64 KiB**（注释口径：≈16–20k tokens，约 1M 上下文的 2%），保留 **head 46 KiB + tail 16 KiB + 2 KiB marker 预留**，超限后附总字节数提示。

写进去的原则原话：「不在这个边界再造第二套存储或引用机制」。**工具作者不要自己再实现一套截断。**

### 3.5 模型看到的投影是第二层

`agent/loop.go:616 modelToolResultMessage`：

- 正常结果取 **Head** 截断。
- **失败结果且被截断时改取 Tail** —— 保住错误原因，让模型能自我纠正。
- 附 `[truncated: showing X/Y lines]` 并提示用过滤/解析工具取局部。
- 原则原话：「event 保留规范结果，只有面向模型的投影受限」。**全量结果进事件与账本，模型只看有界视图。**

### 3.6 事件关联

`ExecuteToolRequest` 把每次调用包成 `aop.Event`，带 `call_id / turn_id / duration_ms`。进度是独立 progress 事件（按行切分、跳空行），不与最终结果混在同一条消息。

---

## 4. 提示词侧规范

### 4.1 只写四类内容

1. **角色与可见面**：这个 agent 看到什么、看不到什么。
2. **工具选择规则**：按证据或意图条件选，不写死调用顺序。
3. **成功判据**：可观察的事实。例：命令回显里出现 `uid=` 才算命中。
4. **停手线与失败处理**：参数错 → 改参数重试一次；环境缺失 → 换路径；同一调用不重复超过 2 次。

### 4.2 绝对不写

- 参数表、命令行、默认值、字段约束 —— 全部归工具定义。
- JSON Schema 片段、「请严格按此格式返回 JSON」。
- 授权来源与范围解释 —— 授权原文逐字带入，不加解释。
- 「不得 / 只能 / 停在某一步」的静态硬拦截 —— 约束来自项目文档与范围规则表，不由提示词设定。
- 已经由 harness 渲染的内容（工具清单、技能清单、环境变量）—— 重复即噪音。

依据：4zrcin `AGENTS.md` §2「工具用法、命令行与默认参数归 harness 工具描述，缺漏改 harness，不在下游重复补丁」「提示词只放不写就会静默失败且拿不到的事实」。

### 4.3 六段模板（可直接复制）

```markdown
## 角色
<一行身份 + 一行职责边界。不写能力清单。>

## 可见面
<本轮能拿到的材料：意图原文、内置约束原文、账本引用、现场输出。>
<明确写出看不到什么，避免模型猜测。>

## 工具使用
- 可用工具与参数以工具定义为准，本文不复述参数、命令行与默认值。
- 选择规则：<条件 → 工具>，例：入口未确认时先探测；已确认后再选测试工具。
- 成功判据：<可观察事实>。
- 失败处理：参数错 → 改参数重试一次；环境缺失 → 换路径；同一调用不重复超过 2 次。
- 结果边界：单条结果超过 64KiB 会被 head/tail 截断，需要局部内容用过滤/解析工具取。

## 停手线
<什么情况下必须停：证据已闭环、目标不可达、越出已授权范围、需要人工决定。>

## 输出要求
<交回什么：事实与证据的引用、未决线索、下一步建议。>
<不要求格式化的 JSON；需要结构化就定义契约与测试。>
```

### 4.4 段落顺序与长度

- 顺序固定：角色 → 可见面 → 工具使用 → 停手线 → 输出要求。判断依赖在前，规则在后。
- 长度按「本轮预算」控制，4zrcin 的指挥官回合已有 `prompt_budget_test.go` 守上限；新增段落必须过这条测试。
- 每轮重复发送的长段落是固定成本。只在「可能丢记忆」的回合出现的内容（摘要、bounded-list 说明）按 `RoundContext` 门控，参考 `prompt_digest_gate_test.go`：fresh / rotated / compacted / restarted 发，普通 resume 不发。

---

## 5. 落点：改哪里

### 5.1 harness 侧（跨产品复用）

提示词由 section 组装，`agent/prompt/prompt.go` 提供稳定 ID：

```
identity / authorization / environment / tools / commands / skills /
loaded_skills / principles / constraints / instructions / evaluator /
compact / request
```

`Document` 支持 `Add / Replace / Remove / Before / After / Reset`，按扩展注册顺序生效。

插入新段落用 Before/After，**不要 Replace 内置渲染器**：

```go
doc.Before(prompt.SectionTools, "role.tool_policy", func(_ context.Context, in prompt.Context) (string, error) {
    return toolPolicyText(in), nil
})
```

### 5.2 4zrcin 侧（产品提示词）

- 指挥官回合提示词：`internal/decider/decider.go` 的 `CommanderRoundPrompt(board, stateText, docs, ctxStatus, roundContext)`
- 执行者任务书：`internal/api/prompt.go` 的 `BuildPrompt*`。「本意图历史」每行带该次尝试的结束类别与产出（事实数、线索数），没有结算记录的旧行不带类别；「派生自这些事实」每行带前提可靠性标注——观察次数与是否一致、是否否定结论、更正次数；没有可归属覆盖格的前提不写，单次观察不标已确认，不重复写年龄。措辞在 `internal/api/kalman_prompt.go`，提示词里只留一行调用。
- 已存在的守卫测试（改提示词必须同时过，都在 `internal/decider/`）：
  - `prompt_budget_test.go` —— 长度预算
  - `prompt_authorization_count_test.go` —— 授权口径出现次数
  - `prompt_no_adjudication_test.go` —— 不许替模型做判定
  - `prompt_digest_gate_test.go` —— 摘要类内容只在可能丢记忆的回合出现
  - `commander_prompt_test.go` —— 指挥官回合的段落契约

### 5.3 工具/协议库侧

- 工具定义：`coretool.Def` + args struct。
- 参数语义校验：写在协议库一份（4zops `ops/` 的 `Validate`、4zwebshell `webshell/` 的凭据校验），工具与前端共用同一个函数，不各抄一遍。

---

## 6. 验收

改完提示词或工具定义，按顺序验：

1. 单测：预算、授权次数、禁判定、摘要门控四条。
2. 行为：跑一轮真实回合，看模型是否照规则选工具、是否在无证据时乱打、是否重复同一调用。
3. 归因：规则写了但不生效时，**先查工具 Description 是否缺「何时不用」与「返回形态」**，再考虑加提示词。加提示词是最后手段，不是第一手段。

反面验收：不要用「断言提示词文本包含某句」来自证有效。文本存在不等于行为发生。

---

## 7. 反模式清单

- 把参数表 / JSON Schema 抄进提示词。
- 同一份契约在工具描述与提示词里各写一遍，措辞还不一致。
- 用提示词要求模型输出 JSON，却不定义字段契约与测试。
- 在提示词里写授权解释、范围分类、「哪些不算授权」。
- 用硬编码步骤、模板话术、兜底默认值替换模型判断（4zrcin `AGENTS.md` §1：评估改动的第一标准是是否削弱模型自主性）。
- 自己再实现一套结果截断逻辑。
- 每轮重发同段摘要，不做门控。

---

## 8. 代码骨架（最小可用）

```go
// 输入：类型即 schema
type ExecArgs struct {
    Command string `json:"command" jsonschema:"description=Shell command to run."`
    Wait    int    `json:"wait,omitempty" jsonschema:"minimum=0,description=Foreground wait seconds. Omit = wait until done."`
}

func (t *ExecTool) Name() string        { return "exec" }
func (t *ExecTool) Description() string { return execDescription }
func (t *ExecTool) Definition() *aop.ToolDefinition {
    return coretool.Def("exec", execDescription, ExecArgs{})
}

func (t *ExecTool) Execute(ctx context.Context, arguments string) (*aop.ToolResult, error) {
    args, err := coretool.ParseArgs[ExecArgs](arguments)
    if err != nil {
        return coretool.ErrorResult(err.Error()), nil   // 错误走结果，不穿边界
    }
    out, runErr := t.run(ctx, args)
    if runErr != nil {
        return coretool.ErrorResult(runErr.Error()), nil
    }
    return coretool.TextResult(out), nil                 // 截断由边界统一做
}
```
