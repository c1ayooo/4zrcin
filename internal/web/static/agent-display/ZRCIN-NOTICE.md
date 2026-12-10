# ZRCIN 集成说明

本目录的 `index.html` 来自 https://github.com/cyberdaddyleo/agent-display
（快照 `ff44824a741d9b2a767b82f39d3dd34c75c87e3f`），按仓库根目录 `LICENSE`
的 PolyForm Noncommercial License 1.0.0 使用；非商业用途，保留
`Required Notice: Copyright (c) 2026 赛博老爸`。

相对原文件的改动只有三处，均不改变视觉与动画：

1. 在 FORGE 挂载函数末尾增加 `host.__zrcinForge(data)`，接收宿主推送的项目数据。
2. 在 `updateUI` 末尾调用 `applyBridge()`，把真实工单、Agent、零件、事件流与
   遥测覆盖到原 DOM；原模拟动画继续运行。
3. 在 `</body>` 前增加 Esc 回传 `postMessage`，让宿主返回项目概览。

数据桥由 `web/src/views/Situation.tsx` 与 `web/src/situation/forge-data.ts`
实现；宿主每 5 秒推送一次 `board`、`changes`、`usage` 的映射结果。
