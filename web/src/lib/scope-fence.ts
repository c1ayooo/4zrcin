// 范围围栏的前端纯逻辑（web/tests/scope-fence.test.ts 锁行为）。
// 界面只做展示与提交；默认值、错误映射与 id 分配都在这层。
// 字段名即节点的解析 schema，见 internal/scope 与 harness fork 的 Go 类型。
import { ApiError } from './api.ts'
import type { FenceConfig, FieldError, ScopeRulesSet } from './types.ts'

/** 一张从未保存过的新表：停用的草稿，不判任何东西。命令围栏缺省动作沿用
 *  控制面惯例 review（转人工），不是放行。 */
export function emptyScopeRulesSet(): ScopeRulesSet {
  return {
    enabled: false,
    default_action: 'record',
    shadow: false,
    rules: [],
    command: { enabled: false, default_action: 'review', rules: [] },
  }
}

export function emptyFenceConfig(): FenceConfig {
  return {
    enabled_commands: false,
    commands: [],
    enabled_domains: false,
    domains: [],
    enabled_allow_domains: false,
    allow_domains: [],
  }
}

/** 服务端逐字段错误 → field → message。 */
export function errorMap(errors?: FieldError[]): Map<string, string> {
  const map = new Map<string, string>()
  for (const e of errors ?? []) map.set(e.field, e.message)
  return map
}

export function fieldError(errors: Map<string, string>, field: string): string | undefined {
  return errors.get(field)
}

/** 第一个空闲的行号 id（r1、r2…）：删除后再新增不撞已有行；操作员手改过的
 *  id 不是编号形状，编号必须绕开。 */
export function nextRowID(existing: string[], prefix: string): string {
  const taken = new Set(existing)
  let n = 1
  while (taken.has(`${prefix}${n}`)) n++
  return `${prefix}${n}`
}

/** 动作读作严重度：record 只是记录，review 转人工，block/deny 是拒绝。 */
export function actionBadgeVariant(action: string): 'info' | 'warning' | 'danger' | 'outline' {
  switch (action) {
    case 'record':
      return 'info'
    case 'review':
      return 'warning'
    case 'block':
    case 'deny':
      return 'danger'
    default:
      return 'outline'
  }
}

/** 保存失败给操作员的一句话：逐字段错误点名第一处，冲突说刷新，403 说身份。 */
export function saveErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'document_conflict') {
      return '配置已被改过：刷新看当前版再改，别覆盖刚保存的内容。'
    }
    if (error.status === 403) return '只有操作员能改这份配置。'
    const body = error.body as { errors?: FieldError[] } | undefined
    const first = body?.errors?.[0]
    if (first) {
      const rest = (body?.errors?.length ?? 1) - 1
      return `${first.field}：${first.message}${rest > 0 ? `（另有 ${rest} 处问题）` : ''}`
    }
    return error.message
  }
  return error instanceof Error ? error.message : String(error)
}
