import type { Rule, RuleGeneratedBy, RuleKind, RuleOrigin, RulesNodeState, RulesNodeSyncRow, RulesStatus } from './types'

/** A status kind the shared StatusIndicator and Badge both know. */
export type RuleStatus = 'success' | 'warning' | 'error' | 'idle'

/** The badge variant of each status kind. */
export const RULE_BADGE: Record<RuleStatus, 'success' | 'warning' | 'danger' | 'muted'> = {
  success: 'success',
  warning: 'warning',
  error: 'danger',
  idle: 'muted',
}

/** One row's identity. Built-in POC titles are not unique: several templates
 *  share an info.name, while the id is unique and is what the content endpoint
 *  addresses. Keying a row by its title gives React duplicate keys, whose
 *  surplus fibers survive a list change as detached, unclickable rows. An
 *  instance file can hold several entries (fingerprints, a POC list, a
 *  mapping's keys), so its path plus the entry name is what tells them apart. */
export function ruleKey(rule: Rule): string {
  if (rule.origin !== 'builtin' && rule.path) {
    return `${rule.path}#${rule.id || rule.name}`
  }
  return `${rule.kind}:${rule.id || rule.name}`
}

/** Rows the library can show, each with a key unique on this page.
 *
 *  A nameless row has no detail to open, so it is hidden. Two rows sharing an
 *  identity (two same-named fingers in one instance file, or a malformed list
 *  with the same POC twice) are disambiguated by their order: duplicate React
 *  keys lose fibers when the list changes, and the leftover DOM rows look
 *  blank and click nothing. Keys of ordinary rows stay stable across reloads. */
export function visibleRules(rules: Rule[]): { rule: Rule; key: string }[] {
  const seen = new Map<string, number>()
  const rows: { rule: Rule; key: string }[] = []
  for (const rule of rules) {
    if (!rule.name.trim()) continue
    const base = ruleKey(rule)
    const n = seen.get(base) ?? 0
    seen.set(base, n + 1)
    rows.push({ rule, key: n === 0 ? base : `${base}#${n}` })
  }
  return rows
}

/** What the node said about an instance or generated rule. A built-in carries
 *  no report: the node started with it. */
export function nodeState(rule: Rule): { label: string; status: RuleStatus } | null {
  if (rule.origin === 'builtin') return null
  switch (rule.state) {
    case 'applied':
      return { label: '已生效', status: 'success' }
    case 'pending':
      return { label: '等节点空闲', status: 'warning' }
    case 'failed':
      return { label: '失败', status: 'error' }
    default:
      return { label: '节点未上报', status: 'idle' }
  }
}

/** The one line under the page name: whether the node reports, and whether
 *  anything is waiting for it. */
export function nodeStatus(
  status: RulesStatus | undefined,
): { label: string; status: RuleStatus } | null {
  if (!status) return null
  if (!status.reported) return { label: '节点未上报', status: 'idle' }
  const state = status.state
  if (!state?.available) return { label: '节点没有扫描引擎', status: 'error' }
  if (state.error) return { label: '规则目录不可读', status: 'error' }
  if (state.pending) return { label: '等节点空闲', status: 'warning' }
  return { label: '节点已上报', status: 'success' }
}

/** The three origins, named and coloured: built-ins are muted, the operator's
 *  files take the primary tint, an executioner's entries are informational. */
export function originMeta(origin: RuleOrigin): {
  label: string
  variant: 'muted' | 'primary' | 'info'
} {
  switch (origin) {
    case 'builtin':
      return { label: '内置', variant: 'muted' }
    case 'generated':
      return { label: 'executor生成', variant: 'info' }
    default:
      return { label: '本实例', variant: 'primary' }
  }
}

/** The built-in count line for a kind. `undefined` is a manifest the node
 *  never wrote: "not reported", never zero. A reported zero is a real count
 *  (the manifest exists and lists nothing). */
export function builtinSummary(count: number | undefined): {
  label: string
  status: RuleStatus
} {
  if (count === undefined) return { label: '内置未上报', status: 'idle' }
  return { label: `内置 ${count} 条`, status: 'idle' }
}

/** A generated rule's provenance in one line, skipping empty fields. */
export function generatedByText(source: RuleGeneratedBy): string {
  return [source.project, source.intent, source.run, source.node, source.at].filter(Boolean).join(' · ')
}

/** Whether the row is an executioner's entry still under <kind>/gen/. */
export function promotable(rule: Rule): boolean {
  return rule.origin === 'generated' && Boolean(rule.path && rule.path.includes('/gen/'))
}

/** The name the content endpoint addresses a built-in by: a POC's or proton
 *  template's id, otherwise the rule's name. */
export function contentName(rule: Rule): string {
  return rule.id || rule.name
}

/** The word for one node's library sync result. The node's own state is the
 *  only truth here; an unknown value is shown as the shell wrote it. */
export function nodeSyncState(row: RulesNodeSyncRow): { label: string; status: RuleStatus } {
  switch (row.state) {
    case 'synced':
      return { label: '已同步', status: 'success' }
    case 'pending':
      return { label: '等节点空闲', status: 'warning' }
    case 'failed':
      return { label: '同步失败', status: 'error' }
    case 'unsupported':
      return { label: '节点不支持', status: 'error' }
    case 'unanswered':
      return { label: '未应答', status: 'warning' }
    case 'skipped':
      return { label: '已跳过（capture）', status: 'idle' }
    case 'unreported':
      return { label: '未上报', status: 'idle' }
    default:
      return { label: row.state, status: 'idle' }
  }
}

/** The aggregate line for the node disclosure: how many nodes report the
 *  library, and the worst node state when one needs attention. */
export function nodeSyncSummary(rows: RulesNodeSyncRow[] | undefined): { label: string; status: RuleStatus } | null {
  if (!rows || rows.length === 0) return null
  let synced = 0
  let warning = false
  let failed = false
  for (const row of rows) {
    const state = nodeSyncState(row).status
    if (state === 'success') synced++
    if (state === 'warning') warning = true
    if (state === 'error') failed = true
  }
  const label = `${synced}/${rows.length} 节点已同步`
  if (failed) return { label, status: 'error' }
  if (warning) return { label, status: 'warning' }
  return { label, status: synced === rows.length ? 'success' : 'idle' }
}

/** A generated rule that came back from a remote node: its source block names
 *  the node. The row is a normal generated entry (promote and delete use the
 *  same path/revision actions). */
export function remoteGenerated(rule: Rule): boolean {
  return rule.origin === 'generated' && Boolean(rule.generated_by?.node)
}

/** One engine's unfinished handoff, as the node reported it. */
export interface HandoffRow {
  engine: string
  label: string
  reason: string
  at?: string
}

const HANDOFF_LABELS: Record<string, string> = {
  gogo_fingers: 'gogo 指纹',
  gogo_pocs: 'gogo POC',
  zombie: 'zombie',
}

/** The node's handoff failures, ready for the page: one row per engine that
 *  still has an error. An engine the node retried successfully is absent from
 *  the state file and therefore absent here. */
export function handoffRows(state: RulesNodeState | undefined): HandoffRow[] {
  const handoffs = state?.handoffs
  if (!handoffs) return []
  return Object.keys(handoffs)
    .sort()
    .flatMap((engine) => {
      const reason = (handoffs[engine]?.error ?? '').trim()
      if (!reason) return []
      return [{ engine, label: HANDOFF_LABELS[engine] ?? engine, reason, at: handoffs[engine]?.at }]
    })
}

/** One kind's label in the pickers. A per-call kind says so instead of
 *  carrying a built-in count: the shell's registry is the only list, so the
 *  page reads the flag from the API and keeps no second set of names. */
export function kindOptionLabel(kind: RuleKind, builtinCount?: number): string {
  if (kind.per_call) return `${kind.label} · 按次`
  return builtinCount === undefined ? kind.label : `${kind.label} · 内置 ${builtinCount}`
}
