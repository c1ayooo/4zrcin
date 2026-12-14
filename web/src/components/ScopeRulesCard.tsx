// 项目范围规则表与每项目出口代理。
// 编辑契约与三份文档一致：保存带回读到的 revision，409 是冲突；写入被整份
// 拒绝时服务端逐字段返回错误，本卡把每条错误放回它指的那一行。
// 字段名即节点的解析 schema，不改名；这里不重复服务端的校验判断。
import { useState } from 'react'
import { Pencil, Plus, Save, Trash2, X } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SkeletonCard,
  Switch,
} from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api, ApiError } from '@/lib/api'
import { revisionLine } from '@/lib/documents'
import { useLoad } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { actionBadgeVariant, emptyScopeRulesSet, errorMap, fieldError, nextRowID, saveErrorMessage } from '@/lib/scope-fence'
import type { EgressProxyView, ScopeCommandRule, ScopeRulesSet, ScopeRulesView, ScopeRuleRow } from '@/lib/types'

const SCOPE_ACTIONS = [
  { value: 'record', label: '记录' },
  { value: 'review', label: '转人工' },
  { value: 'block', label: '拦截' },
]

const COMMAND_TARGET_HINT = '*、域名或网段'

function actionLabel(action: string): string {
  return SCOPE_ACTIONS.find((a) => a.value === action)?.label ?? action
}

function stateBadge(configured: boolean, on: boolean) {
  if (!configured) return <Badge size="sm" variant="outline">未配置</Badge>
  return <Badge size="sm" variant={on ? 'success' : 'muted'}>{on ? '已启用' : '已停用'}</Badge>
}

export function ScopeRulesCard() {
  const scope = useLoad(api.scopeRules, [])
  return <ScopeRulesPanel scope={scope} />
}

/** 卡片本体。项目设置页自己取一次数后传进来，避免同一页再发一遍请求。 */
export function ScopeRulesPanel({ scope }: { scope: AsyncState<ScopeRulesView> }) {
  const [editing, setEditing] = useState(false)
  const view = scope.data

  return (
    <Panel
      data-testid="scope-rules-card"
      title="范围规则"
      extra={
        view && !editing ? (
          <Button size="xs" variant="outline" onClick={() => setEditing(true)}>
            <Pencil className="h-3.5 w-3.5" /> 编辑
          </Button>
        ) : undefined
      }
      bodyClassName="space-y-3"
    >
      {scope.loading && !scope.data ? (
        <SkeletonCard />
      ) : scope.error ? (
        <Callout tone="destructive">范围规则没读到：{scope.error}</Callout>
      ) : view && editing ? (
        <ScopeRulesEditor base={view} onDone={() => { setEditing(false); scope.reload() }} onCancel={() => setEditing(false)} />
      ) : view ? (
        <ScopeRulesReadonly view={view} />
      ) : null}
    </Panel>
  )
}

function ScopeRulesReadonly({ view }: { view: ScopeRulesView }) {
  const set = view.set
  return (
    <div className="space-y-3" data-testid="scope-rules-readonly">
      <div className="flex flex-wrap items-center gap-1.5">
        {stateBadge(view.configured, !!set?.enabled)}
        {set?.shadow && <Badge size="sm" variant="info">影子</Badge>}
        {set && <Badge size="sm" variant="muted">默认 {actionLabel(set.default_action)}</Badge>}
        <Badge size="sm" variant="muted" className="font-mono zrcin-nums">{view.revision > 0 ? `v${view.revision}` : '未改过'}</Badge>
      </div>
      {!set ? (
        <EmptyState
          compact
          title="还没配规则表"
          description="没配置时不给节点发任何围栏扩展。"
        />
      ) : (
        <>
          <RuleRowList rules={set.rules} />
          {(!set.rules || set.rules.length === 0) && (
            <p className="text-caption text-ink-3">没有规则行：所有请求都按默认动作判定。</p>
          )}
          {set.command && (set.command.enabled || (set.command.rules?.length ?? 0) > 0) && (
            <div className="space-y-1.5 border-t border-hairline pt-2">
              <p className="text-eyebrow text-ink-3">
                命令规则{set.command.enabled ? '' : '（停用）'} · 默认 {actionLabel(set.command.default_action)}
              </p>
              {(set.command.rules ?? []).map((rule) => (
                <div key={rule.id} className="flex flex-wrap items-center gap-1.5 text-ui text-ink-2">
                  <Badge size="sm" variant={actionBadgeVariant(rule.action)}>{actionLabel(rule.action)}</Badge>
                  <span className="zrcin-mono zrcin-break">{rule.target}</span>
                  <span className="zrcin-mono zrcin-break text-ink-3">{rule.content}</span>
                  {rule.desc && <span className="text-caption text-ink-3 zrcin-break">{rule.desc}</span>}
                </div>
              ))}
            </div>
          )}
          {view.updated_by && (
            <p className="text-caption text-ink-3">{revisionLine({ revision: view.revision, updated_at: view.updated_at, updated_by: view.updated_by })}</p>
          )}
        </>
      )}
    </div>
  )
}

function RuleRowList({ rules }: { rules: ScopeRuleRow[] }) {
  if (!rules?.length) return null
  return (
    <div className="space-y-1">
      {rules.map((rule) => (
        <div key={rule.id} className="flex flex-wrap items-center gap-1.5 text-ui text-ink-2">
          <Badge size="sm" variant={actionBadgeVariant(rule.action)}>{actionLabel(rule.action)}</Badge>
          <span className="zrcin-mono">{rule.method || '*'}</span>
          <span className="zrcin-mono zrcin-break">{rule.host}</span>
          <span className="zrcin-mono zrcin-break text-ink-3">{rule.path_prefix || '/'}</span>
        </div>
      ))}
    </div>
  )
}

export function ScopeRulesEditor({ base, onDone, onCancel }: { base: ScopeRulesView; onDone: () => void; onCancel: () => void }) {
  const [set, setDraft] = useState<ScopeRulesSet>(() => base.set ?? emptyScopeRulesSet())
  const [revision, setRevision] = useState(base.revision)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [errors, setErrors] = useState<Map<string, string>>(new Map())

  function update(fn: (draft: ScopeRulesSet) => ScopeRulesSet) {
    setDraft((current) => fn(current))
  }

  async function save() {
    if (busy) return
    setBusy(true)
    setError('')
    setErrors(new Map())
    try {
      const saved = await api.saveScopeRules({ revision, set })
      setRevision(saved.revision)
      onDone()
    } catch (e) {
      setError(saveErrorMessage(e))
      if (e instanceof ApiError && e.status === 400) {
        const body = e.body as { errors?: { field: string; message: string }[] } | undefined
        setErrors(errorMap(body?.errors))
      }
    } finally {
      setBusy(false)
    }
  }

  const command = set.command ?? { enabled: false, default_action: 'review', rules: [] }

  return (
    <div className="space-y-3" data-testid="scope-rules-editor">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        <label className="flex items-center gap-2 text-ui text-ink-2">
          <Switch checked={set.enabled} onCheckedChange={(on) => update((d) => ({ ...d, enabled: on }))} aria-label="启用范围规则" />
          启用
        </label>
        <label className="flex items-center gap-2 text-ui text-ink-2">
          <Switch checked={set.shadow} onCheckedChange={(on) => update((d) => ({ ...d, shadow: on }))} aria-label="影子模式" />
          影子模式（只打标放行）
        </label>
        <label className="flex items-center gap-2 text-ui text-ink-2">
          默认动作
          <ActionSelect value={set.default_action} onChange={(v) => update((d) => ({ ...d, default_action: v }))} />
        </label>
        {fieldError(errors, 'default_action') && (
          <p role="alert" className="text-caption text-destructive">{fieldError(errors, 'default_action')}</p>
        )}
      </div>

      <div className="space-y-2">
        <p className="text-eyebrow text-ink-3">请求规则（方法 · 主机 · 路径前缀）</p>
        {(set.rules ?? []).map((rule, index) => (
          <ScopeRuleEditorRow
            key={rule.id}
            rule={rule}
            index={index}
            errors={errors}
            onChange={(next) => update((d) => ({ ...d, rules: d.rules.map((r, i) => (i === index ? next : r)) }))}
            onRemove={() => update((d) => ({ ...d, rules: d.rules.filter((_, i) => i !== index) }))}
          />
        ))}
        <Button
          size="xs"
          variant="outline"
          onClick={() =>
            update((d) => ({
              ...d,
              rules: [...d.rules, { id: nextRowID(d.rules.map((r) => r.id), 'r'), action: 'record', method: '*', host: '', path_prefix: '/' }],
            }))
          }
        >
          <Plus className="h-3.5 w-3.5" /> 加规则行
        </Button>
      </div>

      <div className="space-y-2 border-t border-hairline pt-3">
        <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
          <p className="text-eyebrow text-ink-3">命令规则</p>
          <label className="flex items-center gap-2 text-ui text-ink-2">
            <Switch checked={command.enabled} onCheckedChange={(on) => update((d) => ({ ...d, command: { ...command, enabled: on } }))} aria-label="启用命令规则" />
            启用
          </label>
          <label className="flex items-center gap-2 text-ui text-ink-2">
            默认动作
            <ActionSelect value={command.default_action} onChange={(v) => update((d) => ({ ...d, command: { ...command, default_action: v } }))} />
          </label>
          {fieldError(errors, 'command.default_action') && (
            <p role="alert" className="text-caption text-destructive">{fieldError(errors, 'command.default_action')}</p>
          )}
        </div>
        {(command.rules ?? []).map((rule, index) => (
          <CommandRuleEditorRow
            key={rule.id}
            rule={rule}
            index={index}
            errors={errors}
            onChange={(next) => update((d) => ({ ...d, command: { ...command, rules: (command.rules ?? []).map((r, i) => (i === index ? next : r)) } }))}
            onRemove={() => update((d) => ({ ...d, command: { ...command, rules: (command.rules ?? []).filter((_, i) => i !== index) } }))}
          />
        ))}
        <Button
          size="xs"
          variant="outline"
          onClick={() =>
            update((d) => ({
              ...d,
              command: {
                ...command,
                rules: [...(command.rules ?? []), { id: nextRowID((command.rules ?? []).map((r) => r.id), 'c'), action: 'review', target: '*', content: '' }],
              },
            }))
          }
        >
          <Plus className="h-3.5 w-3.5" /> 加命令行
        </Button>
      </div>

      {error && <Callout tone="destructive">{error}</Callout>}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="xs" onClick={() => void save()} disabled={busy}>
          <Save className="h-3.5 w-3.5" /> {busy ? '保存中…' : '保存'}
        </Button>
        <Button size="xs" variant="ghost" onClick={onCancel} disabled={busy}>
          <X className="h-3.5 w-3.5" /> 取消
        </Button>
      </div>
    </div>
  )
}

function ActionSelect({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className="h-8 w-[6.5rem]" aria-label="动作">
        <span>{actionLabel(value)}</span>
      </SelectTrigger>
      <SelectContent>
        {SCOPE_ACTIONS.map((a) => (
          <SelectItem key={a.value} value={a.value}>{a.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function RowError({ message }: { message?: string }) {
  if (!message) return null
  return (
    <p role="alert" className="text-caption text-destructive">
      {message}
    </p>
  )
}

function ScopeRuleEditorRow({
  rule,
  index,
  errors,
  onChange,
  onRemove,
}: {
  rule: ScopeRuleRow
  index: number
  errors: Map<string, string>
  onChange: (next: ScopeRuleRow) => void
  onRemove: () => void
}) {
  const rowError = (col: string) => fieldError(errors, `rules[${index}].${col}`)
  return (
    <div className="space-y-1.5 rounded-lg border border-hairline p-2.5">
      <div className="grid items-start gap-2 md:grid-cols-[6.5rem_minmax(0,1fr)_minmax(0,1fr)_7.5rem_2rem]">
        <Input
          className="h-8 font-mono text-ui"
          aria-label="方法"
          placeholder="* 或 GET|POST"
          spellCheck={false}
          autoCapitalize="characters"
          value={rule.method}
          onChange={(e) => onChange({ ...rule, method: e.target.value })}
        />
        <Input
          className="h-8 font-mono text-ui"
          aria-label="主机"
          placeholder="example.com 或 10.0.0.0/8"
          spellCheck={false}
          autoCapitalize="none"
          value={rule.host}
          onChange={(e) => onChange({ ...rule, host: e.target.value })}
        />
        <Input
          className="h-8 font-mono text-ui"
          aria-label="路径前缀"
          placeholder="/"
          spellCheck={false}
          value={rule.path_prefix}
          onChange={(e) => onChange({ ...rule, path_prefix: e.target.value })}
        />
        <ActionSelect value={rule.action} onChange={(v) => onChange({ ...rule, action: v })} />
        <Button size="icon-sm" variant="ghost" aria-label={`删除规则 ${rule.id}`} onClick={onRemove}>
          <Trash2 className="h-3.5 w-3.5" />
        </Button>
      </div>
      <RowError message={rowError('id') ?? rowError('method') ?? rowError('host') ?? rowError('path_prefix') ?? rowError('action')} />
    </div>
  )
}

function CommandRuleEditorRow({
  rule,
  index,
  errors,
  onChange,
  onRemove,
}: {
  rule: ScopeCommandRule
  index: number
  errors: Map<string, string>
  onChange: (next: ScopeCommandRule) => void
  onRemove: () => void
}) {
  const rowError = (col: string) => fieldError(errors, `command.rules[${index}].${col}`)
  return (
    <div className="space-y-1.5 rounded-lg border border-hairline p-2.5">
      <div className="grid items-start gap-2 md:grid-cols-[9rem_minmax(0,1fr)_7.5rem_2rem]">
        <Input
          className="h-8 font-mono text-ui"
          aria-label="命令对象"
          placeholder={COMMAND_TARGET_HINT}
          spellCheck={false}
          autoCapitalize="none"
          value={rule.target}
          onChange={(e) => onChange({ ...rule, target: e.target.value })}
        />
        <Input
          className="h-8 font-mono text-ui"
          aria-label="命令内容正则"
          placeholder="正则，或 * 匹配全部"
          spellCheck={false}
          value={rule.content}
          onChange={(e) => onChange({ ...rule, content: e.target.value })}
        />
        <ActionSelect value={rule.action} onChange={(v) => onChange({ ...rule, action: v })} />
        <Button size="icon-sm" variant="ghost" aria-label={`删除命令规则 ${rule.id}`} onClick={onRemove}>
          <Trash2 className="h-3.5 w-3.5" />
        </Button>
      </div>
      <Input
        className="h-8 text-ui"
        aria-label="说明"
        placeholder="说明（可选）"
        value={rule.desc ?? ''}
        onChange={(e) => onChange({ ...rule, desc: e.target.value })}
      />
      <RowError message={rowError('id') ?? rowError('target') ?? rowError('content') ?? rowError('action')} />
    </div>
  )
}

// ---------------------------------------------------------------------------
// 出口代理：每项目一个绑定，掩码读写。
// ---------------------------------------------------------------------------

export function EgressProxyCard() {
  const egress = useLoad(api.egressProxy, [])
  return <EgressProxyPanel egress={egress} />
}

/** 卡片本体。项目设置页自己取一次数后传进来。 */
export function EgressProxyPanel({ egress }: { egress: AsyncState<EgressProxyView> }) {
  const view = egress.data
  const [editing, setEditing] = useState(false)

  return (
    <Panel
      data-testid="egress-proxy-card"
      title="出口代理"
      extra={
        view && !editing ? (
          <Button size="xs" variant="outline" onClick={() => setEditing(true)}>
            <Pencil className="h-3.5 w-3.5" /> 编辑
          </Button>
        ) : undefined
      }
      bodyClassName="space-y-3"
    >
      {egress.loading && !egress.data ? (
        <SkeletonCard />
      ) : egress.error ? (
        <Callout tone="destructive">出口代理没读到：{egress.error}</Callout>
      ) : view && editing ? (
        <EgressProxyEditor base={view} onDone={() => { setEditing(false); egress.reload() }} onCancel={() => setEditing(false)} />
      ) : view ? (
        <EgressProxyReadonly view={view} />
      ) : null}
    </Panel>
  )
}

function EgressProxyReadonly({ view }: { view: EgressProxyView }) {
  return (
    <div className="space-y-2" data-testid="egress-proxy-readonly">
      <div className="flex flex-wrap items-center gap-1.5">
        {stateBadge(view.configured, view.enabled)}
        <Badge size="sm" variant="muted" className="font-mono zrcin-nums">{view.revision > 0 ? `v${view.revision}` : '未改过'}</Badge>
      </div>
      {view.configured ? (
        <>
          <p className="zrcin-mono zrcin-break text-ui text-ink-2">{view.url}</p>
          {view.updated_by && (
            <p className="text-caption text-ink-3">{revisionLine({ revision: view.revision, updated_at: view.updated_at, updated_by: view.updated_by })}</p>
          )}
        </>
      ) : (
        <p className="text-caption text-ink-3">未配置：会话不走项目代理，节点用自己的默认出口。</p>
      )}
    </div>
  )
}

export function EgressProxyEditor({ base, onDone, onCancel }: { base: EgressProxyView; onDone: () => void; onCancel: () => void }) {
  const [enabled, setEnabled] = useState(base.enabled)
  const [url, setURL] = useState(base.url ?? '')
  const [revision, setRevision] = useState(base.revision)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function save() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const saved = await api.saveEgressProxy({ revision, enabled, url })
      setRevision(saved.revision)
      onDone()
    } catch (e) {
      setError(saveErrorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3" data-testid="egress-proxy-editor">
      <label className="flex items-center gap-2 text-ui text-ink-2">
        <Switch checked={enabled} onCheckedChange={setEnabled} aria-label="启用出口代理" />
        启用
      </label>
      <Input
        className="h-8 font-mono text-ui"
        aria-label="代理地址"
        placeholder="http://127.0.0.1:8080 或 socks5://user:pass@proxy:1080"
        spellCheck={false}
        autoCapitalize="none"
        value={url}
        onChange={(e) => setURL(e.target.value)}
      />
      <p className="text-caption text-ink-3">带 *** 保存会沿用已存凭据。</p>
      {error && <Callout tone="destructive">{error}</Callout>}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="xs" onClick={() => void save()} disabled={busy}>
          <Save className="h-3.5 w-3.5" /> {busy ? '保存中…' : '保存'}
        </Button>
        <Button size="xs" variant="ghost" onClick={onCancel} disabled={busy}>
          <X className="h-3.5 w-3.5" /> 取消
        </Button>
      </div>
    </div>
  )
}
