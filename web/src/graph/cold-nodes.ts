// 冷节点折叠：终态分支从画布上整体收起。
//
// 判定是纯函数：输入构图产物（节点 + 边），输出要折叠的节点 ID 集合与数量。
// 折叠发生在视图模型这一层——被折叠的节点与连线不进画布，布局与命中测试
// 看不到它们；与「隐藏已完成分支」同一口径：账本不变，只改画什么。
//
// 状态口径沿用图谱现状（status.ts / GraphLegend），不另造分类：
//   终态 = done，或 pending 且带停止字段（stopped，即「已停止」）。
//   parked 不是终态：图例写明「已停放……需要时可显式重开」，停放可恢复，
//   不是收尾。
//
// 活跃节点：项目、目标、引用边界；状态不是终态的意图（步骤/虚环）；
// 以及与活跃意图有边相连的事实、步骤、虚环。其余是冷节点。
// 两道停手线：深度 < 2 的冷节点始终保留（项目与第一层方向不上折）；
// 连通的一块冷节点不足 2 个时不折——单独一个点没有「收起一块」的收益，
// 折掉它只会让孤立证据从图上消失。
import type { GraphModel, GraphNode, NodeType } from './model.ts'

/** 永远活跃的节点类型：它们不是某个方向的工作，折掉会丢坐标系或证据入口。 */
const ALWAYS_ACTIVE: ReadonlySet<NodeType> = new Set(['project', 'goal', 'boundary'])

/** 意图节点的终态判定。stopped 是 pending + 停止字段的展示口径（status.ts）。 */
function intentTerminal(node: Pick<GraphNode, 'status' | 'stopped'>): boolean {
  return node.status === 'done' || Boolean(node.stopped)
}

/** 只有工作类节点能被邻接拉成活跃；边界/目标/项目本来就活跃。 */
function isWorkNode(node: GraphNode | undefined): boolean {
  return node?.type === 'fact' || node?.type === 'step' || node?.type === 'ghost'
}

/**
 * 要折叠的冷节点 ID 集合。活跃判据见文件头；集合已按深度与连通块两道
 * 停手线过滤，调用方不需要再补规则。
 */
export function coldNodeIDs(
  model: Pick<GraphModel, 'nodes' | 'edges' | 'byId'>,
): { ids: Set<string>; count: number } {
  const active = new Set<string>()
  const activeIntents = new Set<string>()
  for (const node of model.nodes) {
    if (ALWAYS_ACTIVE.has(node.type)) {
      active.add(node.id)
      continue
    }
    if ((node.type === 'step' || node.type === 'ghost') && !intentTerminal(node)) {
      active.add(node.id)
      activeIntents.add(node.id)
    }
  }
  // 与活跃意图有边相连的事实/步骤/虚环是活跃的（一跳，不沿事实继续扩散：
  // 下游方向活不活跃由它自己的状态决定，不由前提决定）。
  for (const edge of model.edges) {
    if (activeIntents.has(edge.source) && isWorkNode(model.byId.get(edge.target))) {
      active.add(edge.target)
    }
    if (activeIntents.has(edge.target) && isWorkNode(model.byId.get(edge.source))) {
      active.add(edge.source)
    }
  }

  // 冷候选：非活跃且深度 ≥ 2。深度 0/1 是项目与第一层方向，始终保留。
  const candidates = new Set(
    model.nodes.filter((node) => !active.has(node.id) && node.depth >= 2).map((node) => node.id),
  )
  // 冷候选内部的连通块；不足 2 个的块不折。
  const neighbours = new Map<string, string[]>()
  for (const edge of model.edges) {
    if (!candidates.has(edge.source) || !candidates.has(edge.target)) continue
    const forward = neighbours.get(edge.source)
    if (forward) forward.push(edge.target)
    else neighbours.set(edge.source, [edge.target])
    const back = neighbours.get(edge.target)
    if (back) back.push(edge.source)
    else neighbours.set(edge.target, [edge.source])
  }
  const folded = new Set<string>()
  const seen = new Set<string>()
  for (const id of candidates) {
    if (seen.has(id)) continue
    const block = [id]
    seen.add(id)
    for (let cursor = 0; cursor < block.length; cursor += 1) {
      for (const next of neighbours.get(block[cursor]!) ?? []) {
        if (seen.has(next)) continue
        seen.add(next)
        block.push(next)
      }
    }
    if (block.length >= 2) for (const id of block) folded.add(id)
  }
  return { ids: folded, count: folded.size }
}

/**
 * 折叠后的视图模型：冷节点与其连线不进画布，全部索引按剩余节点重建，
 * 让布局、命中测试、搜索与面板都只看见留下的部分。
 */
export function collapseColdNodes(model: GraphModel): { model: GraphModel; count: number } {
  const { ids, count } = coldNodeIDs(model)
  if (count === 0) return { model, count }
  const nodes = model.nodes.filter((node) => !ids.has(node.id))
  const edges = model.edges.filter((edge) => !ids.has(edge.source) && !ids.has(edge.target))
  const byId = new Map(nodes.map((node) => [node.id, node]))
  let maxDepth = 0
  for (const node of nodes) maxDepth = Math.max(maxDepth, node.depth)
  const incoming = new Map<string, string[]>()
  const outgoing = new Map<string, string[]>()
  for (const edge of edges) {
    outgoing.set(edge.source, [...(outgoing.get(edge.source) ?? []), edge.target])
    incoming.set(edge.target, [...(incoming.get(edge.target) ?? []), edge.source])
  }
  return {
    model: {
      nodes,
      edges,
      byId,
      maxDepth,
      edgesById: new Map(edges.map((edge) => [edge.id, edge])),
      stepByIntent: new Map(
        [...model.stepByIntent].filter(([, node]) => byId.has(node.id)),
      ),
      factsById: new Map(
        [...model.factsById].filter(([, fact]) => byId.has(`f:${fact.id}`)),
      ),
      incoming,
      outgoing,
    },
    count,
  }
}
