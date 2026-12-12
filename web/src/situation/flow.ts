// 运行态势页的纯决策层：账本变更 → 粒子事件、游标窗口合并、executor标识色与
// 槽位分配。全部是可测试的纯函数，画布（stage.tsx）只消费这里的结果，不做
// 任何自己的判断。
//
// 术语按 docs/01-architecture.md §3：实体只有意图、事实、线索；变更行是账本
// 日志（store.Change）的 JSON 形态，kind 覆盖 fact/intent/evidence/goal/review/
// playbook/instruction/notebook/document。
//
// 画布上动的只有方案点名的三类变更，其余类型只在页底的变更流里可见，不造
// 粒子：
//   事实/证据类变更   → inflow  汇入中央账本核（事实带来源意图时从它的槽位出发）
//   意图进入待派发    → outflow 从核流出（value.status === 'pending'）
//   意图完成          → settle  落进核内（value.status === 'done'）

/** GET /api/changes 的一行（store.Change 的 JSON，value 为行快照，可能缺省）。 */
export interface ChangeRow {
  seq: number
  kind: string
  id: string
  at: string
  operation?: string
  value?: unknown
}

export type FlowEvent =
  | { type: 'inflow'; seq: number; id: string; intent?: string }
  | { type: 'outflow'; seq: number; id: string; intent: string }
  | { type: 'settle'; seq: number; id: string; intent: string }

/** 账本行快照里我们唯一读取的字段：意图的新状态。 */
interface IntentSnapshot {
  status?: string
}

function intentStatus(value: unknown): string | undefined {
  if (typeof value !== 'object' || value === null) return undefined
  return (value as IntentSnapshot).status
}

/**
 * 变更行 → 粒子事件。`factIntents` 把事实 id 映射到来源意图（来自 board 的
 * recent_facts），映射不中就是未知来源：事件照发，但不带归属，画布不得编造。
 */
export function toFlowEvents(changes: ChangeRow[], factIntents: ReadonlyMap<string, string> = new Map()): FlowEvent[] {
  const events: FlowEvent[] = []
  for (const change of changes) {
    if (change.kind === 'fact' || change.kind === 'evidence') {
      events.push({
        type: 'inflow',
        seq: change.seq,
        id: change.id,
        intent: change.kind === 'fact' ? factIntents.get(change.id) : undefined,
      })
      continue
    }
    if (change.kind !== 'intent') continue
    const status = intentStatus(change.value)
    if (status === 'pending') {
      events.push({ type: 'outflow', seq: change.seq, id: change.id, intent: change.id })
    } else if (status === 'done') {
      events.push({ type: 'settle', seq: change.seq, id: change.id, intent: change.id })
    }
  }
  return events
}

/**
 * 合并续拉窗口：按 seq 去重（游标重叠与同一页内的重复行都折成一条），升序，
 * 只保留最近 `cap` 条——画布只需要能回放的变化窗口，不是全量日志。
 */
export function mergeChanges(known: ChangeRow[], incoming: ChangeRow[], cap = 200): ChangeRow[] {
  const bySeq = new Map<number, ChangeRow>()
  for (const row of known) bySeq.set(row.seq, row)
  for (const row of incoming) bySeq.set(row.seq, row)
  const merged = [...bySeq.values()].sort((a, b) => a.seq - b.seq)
  return merged.length > cap ? merged.slice(merged.length - cap) : merged
}

/**
 * 意图 id → 标识色档位（--actor-1..8 的下标）。FNV-1a：同一意图跨轮询、跨
 * 会话稳定；档位均匀，8 档里没有谁是「主色」。
 */
export function actorIndex(intentId: string): number {
  let hash = 0x811c9dc5
  for (let i = 0; i < intentId.length; i += 1) {
    hash ^= intentId.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193) >>> 0
  }
  return hash % 8
}

export type ActorSide = 'left' | 'right'

/** 画布两侧竖排的一个运行意图：身份色档位 + 左右交替的槽位。 */
export interface ActorSlot {
  intent: string
  title: string
  side: ActorSide
  lane: number
  actor: number
}

interface RunningIntent {
  id: string
  title?: string
  created_at?: string
}

/**
 * 运行中的意图 → 画布槽位。先按创建时间（缺失时按 id，比较键即稳定）排出
 * 竖排次序，再左右交替：左偶右奇，lane 向下成对增长。集合不变时位置不变。
 */
export function assignSlots(running: RunningIntent[]): ActorSlot[] {
  const ordered = [...running].sort((a, b) => {
    const atA = a.created_at ?? ''
    const atB = b.created_at ?? ''
    if (atA !== atB) return atA < atB ? -1 : 1
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })
  return ordered.map((intent, index) => ({
    intent: intent.id,
    title: intent.title ?? intent.id,
    side: index % 2 === 0 ? 'left' : 'right',
    lane: Math.floor(index / 2),
    actor: actorIndex(intent.id),
  }))
}

// ---- 画布总线（左右各一列竖排槽位，超过上限收成 +N） ----

/** 画布一侧最多画的槽位数；多出的收成「+N」。 */
export const BUS_MAX = 8

export interface BusSlot {
  intent: string
  title: string
  actor: number
}

export interface BusSide {
  slots: BusSlot[]
  /** 收拢掉的条数（画布底部「+N」）。 */
  extra: number
}

/** 已排好序的槽位 → 一侧总线：前 BUS_MAX 个保留，余数收拢。 */
export function busSide(ordered: BusSlot[]): BusSide {
  return {
    slots: ordered.slice(0, BUS_MAX),
    extra: Math.max(0, ordered.length - BUS_MAX),
  }
}

interface FrontierLike {
  id: string
  ready?: boolean
}

interface OpenLike {
  id: string
  title?: string
}

/**
 * 右侧总线（待派发）的次序：就绪的排前。有前沿（board.frontier）用它的
 * ready 标志做稳定划分（组内保持原序）；没有前沿退回开放意图的原序。
 */
export function orderPending(
  frontier: FrontierLike[] | undefined,
  open: OpenLike[] | undefined,
): { id: string; title: string }[] {
  if (frontier?.length) {
    const withReady = frontier.map((item) => ({ id: item.id, ready: item.ready ?? false }))
    const ready = withReady.filter((item) => item.ready)
    const blocked = withReady.filter((item) => !item.ready)
    return [...ready, ...blocked].map((item) => ({ id: item.id, title: item.id }))
  }
  return (open ?? []).map((item) => ({ id: item.id, title: item.title ?? item.id }))
}

/**
 * 首屏回放窗口：取最近至多 `max` 条变更（events 已按 seq 升序，slice 即时间
 * 顺序）。这些都是真实账本变更；之后只按增量释放。
 */
export function replayEvents(events: FlowEvent[], max = 40): FlowEvent[] {
  return events.length > max ? events.slice(events.length - max) : events.slice()
}
