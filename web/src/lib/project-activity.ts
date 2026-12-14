import type { FleetProject, ProjectInfo } from './types'

/**
 * 侧栏「进入项目」指向的项目：先给当前有 run 在跑的项目，再看最近一次 run 的
 * 结束（或开始）时间；没有快照数据时按索引原顺序，也就是列表的第一个。
 *
 * 索引本身只有 created 和累计数，没有活动时间戳，所以活跃度只能取自实例快照
 * （api.fleet）。快照迟到或没权限时不能把按钮藏起来，退回索引第一个即可。
 * 两个信号都相等时保留索引顺序：稳定排序让结果可预期，也不假装知道谁更新。
 */
export function mostRecentlyActiveProject(
  projects: ProjectInfo[],
  snapshot: FleetProject[] = [],
): ProjectInfo | undefined {
  if (!projects.length) return undefined
  const byID = new Map(snapshot.map((project) => [project.id, project]))
  const running = (project: ProjectInfo) => byID.get(project.id)?.runs?.running ?? 0
  const latest = (project: ProjectInfo) => {
    const runs = byID.get(project.id)?.recent_runs ?? []
    let newest = 0
    for (const run of runs) {
      const at = Date.parse(run.ended_at ?? run.started_at)
      if (Number.isFinite(at) && at > newest) newest = at
    }
    return newest
  }
  return [...projects].sort((a, b) => running(b) - running(a) || latest(b) - latest(a))[0]
}
