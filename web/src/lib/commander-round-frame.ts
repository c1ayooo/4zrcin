// commander_round 帧的解析（4z，2026-12-16）。
//
// 指挥官一轮的 run 行落账时，项目事件流推一帧 `event: commander_round`，data
// 带 run id 与 purpose。会话页据此立即重读 runs 并把这一轮接进对话，不再靠
// 期待窗口轮询等下一次 5 秒快照。解析在纯模块里：一帧坏数据（不是 JSON、缺
// run id）就当作没有这帧，由轮询兜底，不打断快照流。
export interface CommanderRoundFrame {
  run_id: string
  purpose: string
}

export function parseCommanderRoundFrame(raw: string): CommanderRoundFrame | null {
  try {
    const frame = JSON.parse(raw) as Partial<CommanderRoundFrame>
    const runID = typeof frame?.run_id === 'string' ? frame.run_id.trim() : ''
    if (!runID) return null
    return { run_id: runID, purpose: typeof frame?.purpose === 'string' ? frame.purpose : '' }
  } catch {
    return null
  }
}
