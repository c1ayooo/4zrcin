# Saker 与 4zrcin 行为对照

本文记录 2026-12-13 对 Saker 与 4zrcin 的实时行为观察，结论用于决定 4zrcin 是否回退到
“无 planner、直接派发”的核心架构。

## 1. 观察条件

- 同一台机器、同一 VPN、同一 TSecBench 平台；
- 同一模型配置：`deepseek-v4.1-flash`，OpenCode Go 接口；
- Saker：`~/saker-src`，`127.0.0.1:8088`，运行项目 `p-fgauxc`；
- 4zrcin：`p-lajm6y` 的历史跑分数据（任务已结束）；
- **注意：两者不是同一个 task token，也不是同一组题目，因此分数不能直接比较；
  本文只比较“单位得分成本”和“行为形态”。**

## 2. Saker 当前行为

截至 2026-12-13 20:08：

| 项 | 值 |
|---|---:|
| 分数 | 1600 / 23000 |
| 活跃容器 | 3 |
| intents | 3：b-01 / b-02 / b-03 |
| 已完成 | d-01、d-02；b-01 1/4、b-02 2/6、b-03 1/4 |
| run 数 | 8 |
| 总 token | 3.63M |
| commander token | 1.05M |
| executor token | 2.58M |
| 每分 token | 约 2.3k |

行为形态：

```text
commander → 直接登记 3 个 intent → 执行者并行跑 b-01/b-02/b-03
```

- 没有 planner；
- 没有 `agent_dispatch` / `executors` 中间层；
- commander 轮次少，单轮成本低；
- 起容器、派 intent、执行、提交路径短；
- 当前仍有一个 `stalled:1` 与 `context_unacknowledged`，但项目整体在继续出分。

## 3. 4zrcin 行为

同一时期 4zrcin 项目 `p-lajm6y`：

| 项 | 值 |
|---|---:|
| 分数 | 2000 / 23000 |
| run 数 | 37 |
| 总 token | 44.35M |
| commander token | 约 18.4M |
| 每分 token | 约 22.2k |
| `run_no_progress` | 6 次 |
| 首次得分 | 约 30 分钟 |

行为形态：

```text
commander → agent_dispatch / executors 中间层 → intent 执行
```

- commander 轮次多，单轮 1M+ 常见；
- 事件投影量大，单个 run 可产生 10 万+ 事件；
- 有 `run_no_progress`，长 run 空转能被回收并换题；
- 恢复能力比 Saker 强，但指挥与中间层成本很高。

## 4. 对照

| 维度 | Saker | 4zrcin |
|---|---|---|
| 中间层 | 无 planner / agent_dispatch / executors | 有 agent_dispatch、executors；planner 在工作区已删未提交 |
| 指挥链路 | commander 直接派 intent | commander → 中间层 → intent |
| run 数 | 8 | 37 |
| tokens / 分 | 约 2.3k | 约 22k |
| commander token | 1.05M | 约 18.4M |
| 首次得分 | 较快 | 约 30 分钟 |
| 卡死恢复 | 无 no-progress，依赖人工/重启 | 有 no-progress / token 上限 |
| 事件量 | 较低 | 很高 |

## 5. 结论

1. **Saker 的行为明显更经济。**
   - 更少的中间层；
   - 更少的 commander 轮次；
   - 单位得分 token 约为 4zrcin 的 1/10。

2. **4zrcin 的主要成本来源不是执行者本身，而是：**
   - commander 轮次过多；
   - agent_dispatch / executors 中间层；
   - 事件投影与中间结果放大。

3. **但 4zrcin 的恢复能力更强。**
   - 有 `run_no_progress`；
   - 有 token/上下文上限；
   - 卡住的长 run 会回收到 commander。

4. **推荐目标形态：**

```text
Saker 式的直接派发核心
  + 4zrcin 当前的 no-progress / token 上限 / 恢复逻辑
  + 当前前端
```

这与 [07 核心架构对照](07-core-architecture-comparison.md) 的结论一致：
旧核心快，但不能丢掉恢复能力。

## 6. 局限

- 两者运行的是不同 TSecBench task token，题目组合和已经拿到的 flag 不同；
- Saker 当前 1600 与 4zrcin 之前 2000 不能直接比大小；
- Saker 的 8 个 run 中有 3 个是被本次重启/pause 取消，不是自动回收；
- 样本只有一轮，结论是方向性的，不是统计显著结论。

## 7. 后续

1. 保留当前 Saker 实例继续跑，记录最终分数与 tokens/分；
2. 在 [07](07-core-architecture-comparison.md) 的 worktree 上移植 no-progress；
3. 用新的同一 task token 做一次同题 A/B；
4. 达到“更快 + 不卡死”后再切换 4zrcin 现役。
