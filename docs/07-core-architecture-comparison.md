# 核心架构对照：12-11 无 planner 版本 vs 当前版本

本文记录 2026-12-13 的隔离 A/B 观察，回答一个问题：

> 把核心架构退回到 12-11（`29df48a`，无 planner 的直接派发），同时保留当前前端，
> 是否真的比当前架构更高效？

结论先行：**旧核心的得分效率明显更高，但它缺少停手与恢复能力，不能整体直接回退。**
正确方向是“旧派发核心 + 当前前端 + 当前控制面的 no-progress/token 上限”。

## 1. 基线

| 时间 | 提交 | 说明 |
|---|---|---|
| 2026-12-11 13:42 | `29df48a` | 最后一次“前天”状态；**没有 planner**，commander 直接派发 |
| 2026-12-12 13:23 | `2f0925b` | 引入 planner、`agent_dispatch`、`executors` 等 |
| 2026-12-12 20:22 | `850cfb6` | planner 工作区 UI，master 当前头 |
| 当前工作区 | 未提交 | 已删除 planner；约 332 个文件有未提交改动 |

## 2. 隔离方式

没有改动现役 8090 的工作区，而是：

```text
/home/c1ay/4zrcin-dec11
```

- 从 `29df48a` 建 worktree；
- 把当前构建好的 `internal/web/static` 拷入，保留当前前端；
- 编译出 `/tmp/zrcin-dec11-bin`；
- 独立数据目录、独立端口 8092 / host 18768；
- 同一台机器、同一模型 `deepseek-v4.1-flash`、同一 VPN、同一 TSecBench 平台。

## 3. 观测结果

### 旧核心 `29df48a`

| 指标 | 值 |
|---|---:|
| 起跑到首次得分 | 约 3–5 分钟 |
| 13 分钟得分 | **400** |
| 已拿 flag | d-01、d-02 各 1/1 |
| 总 token | **4.54M** |
| commander token | 2.08M |
| run 数 | 6 |
| 每分 token | **约 11.4k** |

旧核心的行为：

- commander 自己直接 `start` 容器、写 intent、做 submit；
- 不经 planner/agent_dispatch 的额外回合；
- 3 分钟内就拿到 2 个 flag；
- 13 分钟后 a-05 / c-03 / c-06 三个 run 最后事件停在 17:31:41，之后 5 分钟无事件，commander 也没有新回合并未恢复。

### 当前架构（同一平台、同一模型）

| 指标 | 值 |
|---|---:|
| 首次得分 | 约 30 分钟 |
| 约 1 小时得分 | **2000** |
| 总 token | **44.35M** |
| commander token | 约 18.4M |
| run 数 | 37 |
| 每分 token | **约 22.2k** |
| 停手 | 6 次 `run_no_progress` |

当前架构会在长 run 空转时触发 `run_no_progress`，回收意图并换题；但 planner/agent_dispatch 与多轮 commander 使前期得分明显更慢、单位得分成本更高。

## 4. 效率对照

| 指标 | 旧核心 | 当前 | 结论 |
|---|---:|---:|---|
| 每分 token | 约 11.4k | 约 22.2k | 旧核心约好 2 倍 |
| 首次得分时间 | 3–5 分钟 | 约 30 分钟 | 旧核心明显更快 |
| 卡死恢复 | 无 | 有 `run_no_progress` | 当前更好 |
| 13 分钟分数 | 400 | 0 | 旧核心明显更快 |

注意：这是**不同 TSecBench task token**、不同题目组合下的对照，不是严格同题 A/B；结论应作为方向性判断，而不是统计显著性结论。

## 5. 结论

1. **12-11 的无 planner 直接派发核心，得分效率确实更高。**
   - 更少中间回合；
   - 更早起容器、更早 submit；
   - 单位得分 token 约为当前的一半。

2. **但不能整体退回 `29df48a`。**
   - 它没有 `run_no_progress`；
   - 没有 token/上下文硬停；
   - 卡死后不会自动回收；
   - 前端如果直接配旧后端，会缺新接口/字段。

3. **推荐目标形态：**

```text
29df48a 的直接派发核心
  + 当前前端
  + 当前控制面的 no-progress / token 上限 / 恢复逻辑
```

## 6. 下一步

1. 在 `/home/c1ay/4zrcin-dec11` 上移植：
   - `run_no_progress`
   - `max_run_tokens` / `max_run_context_tokens`
   - 卡死检测与重新派发
2. 保留当前 `internal/web/static`。
3. 用新 TSecBench task 再跑一次同题对照。
4. 只有“旧核心 + 恢复”在 A/B 中同时满足“更快”和“不卡死”，才切现役 8090。

## 7. 复现材料

```text
worktree      /home/c1ay/4zrcin-dec11
baseline      29df48a
binary        /tmp/zrcin-dec11-bin
old data      /tmp/zrcin-dec11-data2
old project   p-bod2nr
ports         8092 / 18768
```

旧实例测试结束后已停止，a-05/c-03/c-06 容器已 close；现役 8090 未切换。
