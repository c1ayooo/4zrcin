// 实例红线：对所有项目生效的命令正则、
// 禁达域名与放行域名。保存整份提交；写入被拒时服务端逐字段返回错误，
// 本面板把每条错误放回它指的那一行。这里不重复服务端的校验判断。
import { useState } from 'react'
import { Plus, Save, Trash2 } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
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
import { useLoad } from '@/lib/hooks'
import { emptyFenceConfig, errorMap, fieldError, nextRowID, saveErrorMessage } from '@/lib/scope-fence'
import type { FenceCommand, FenceConfig, FenceDomain } from '@/lib/types'

const REDLINE_ACTIONS = [
  { value: 'deny', label: '拒绝' },
  { value: 'review', label: '转人工' },
]

function actionLabel(action: string): string {
  return REDLINE_ACTIONS.find((a) => a.value === action)?.label ?? action
}

export function RedlinesPanel() {
  const redlines = useLoad(api.redlines, [])
  const fence = redlines.data?.fence

  return (
    <Panel
      data-testid="redlines-panel"
      title="实例红线"
      extra={<Badge variant="outline" size="sm">实例级</Badge>}
      bodyClassName="space-y-3"
    >
      {redlines.loading && !redlines.data ? (
        <SkeletonCard />
      ) : redlines.error ? (
        <Callout tone="destructive">红线没读到：{redlines.error}</Callout>
      ) : (
        // 未配置（{"configured":false,"fence":null}）是最常见的初始状态：
        // 直接给空配置的编辑器，操作员当场就能加第一条红线；编辑器的空行
        // 与「启用」开关本身已经说明了未配置，不再加徽章或说明文字。
        <RedlinesEditor base={fence ?? emptyFenceConfig()} onSaved={redlines.reload} />
      )}
    </Panel>
  )
}

export function RedlinesEditor({ base, onSaved }: { base: FenceConfig; onSaved: () => void }) {
  const [draft, setDraft] = useState<FenceConfig>(() => ({ ...emptyFenceConfig(), ...base }))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [errors, setErrors] = useState<Map<string, string>>(new Map())

  function update(fn: (current: FenceConfig) => FenceConfig) {
    setDraft(fn)
  }

  async function save() {
    if (busy) return
    setBusy(true)
    setError('')
    setErrors(new Map())
    try {
      await api.saveRedlines(draft)
      onSaved()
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

  const commands = draft.commands ?? []
  const domains = draft.domains ?? []
  const allowDomains = draft.allow_domains ?? []

  return (
    <div className="space-y-3" data-testid="redlines-editor">
      <div className="space-y-2">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <p className="text-eyebrow text-ink-3">命令红线</p>
          <label className="flex items-center gap-2 text-ui text-ink-2">
            <Switch checked={draft.enabled_commands} onCheckedChange={(on) => update((d) => ({ ...d, enabled_commands: on }))} aria-label="启用命令红线" />
            启用
          </label>
          {fieldError(errors, 'commands') && (
            <p role="alert" className="text-caption text-destructive">{fieldError(errors, 'commands')}</p>
          )}
        </div>
        {commands.map((rule, index) => (
          <CommandRedlineRow
            key={rule.id}
            rule={rule}
            index={index}
            errors={errors}
            onChange={(next) => update((d) => ({ ...d, commands: (d.commands ?? []).map((r, i) => (i === index ? next : r)) }))}
            onRemove={() => update((d) => ({ ...d, commands: (d.commands ?? []).filter((_, i) => i !== index) }))}
          />
        ))}
        <Button
          size="xs"
          variant="outline"
          onClick={() =>
            update((d) => ({
              ...d,
              commands: [...(d.commands ?? []), { id: nextRowID((d.commands ?? []).map((r) => r.id), 'g'), pattern: '', action: 'deny' }],
            }))
          }
        >
          <Plus className="h-3.5 w-3.5" /> 加命令行
        </Button>
      </div>

      <div className="space-y-2 border-t border-hairline pt-3">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <p className="text-eyebrow text-ink-3">禁达域名</p>
          <label className="flex items-center gap-2 text-ui text-ink-2">
            <Switch checked={draft.enabled_domains} onCheckedChange={(on) => update((d) => ({ ...d, enabled_domains: on }))} aria-label="启用禁达域名" />
            启用
          </label>
          {fieldError(errors, 'domains') && (
            <p role="alert" className="text-caption text-destructive">{fieldError(errors, 'domains')}</p>
          )}
        </div>
        {domains.map((row, index) => (
          <DomainRedlineRow
            key={row.id}
            row={row}
            index={index}
            errors={errors}
            list="domains"
            onChange={(next) => update((d) => ({ ...d, domains: (d.domains ?? []).map((r, i) => (i === index ? next : r)) }))}
            onRemove={() => update((d) => ({ ...d, domains: (d.domains ?? []).filter((_, i) => i !== index) }))}
          />
        ))}
        <Button
          size="xs"
          variant="outline"
          onClick={() =>
            update((d) => ({
              ...d,
              domains: [...(d.domains ?? []), { id: nextRowID((d.domains ?? []).map((r) => r.id), 'd'), host: '' }],
            }))
          }
        >
          <Plus className="h-3.5 w-3.5" /> 加域名
        </Button>
      </div>

      <div className="space-y-2 border-t border-hairline pt-3">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <p className="text-eyebrow text-ink-3">放行域名</p>
          <label className="flex items-center gap-2 text-ui text-ink-2">
            <Switch checked={draft.enabled_allow_domains} onCheckedChange={(on) => update((d) => ({ ...d, enabled_allow_domains: on }))} aria-label="启用放行域名" />
            启用
          </label>
          {fieldError(errors, 'allow_domains') && (
            <p role="alert" className="text-caption text-destructive">{fieldError(errors, 'allow_domains')}</p>
          )}
        </div>
        {allowDomains.map((row, index) => (
          <DomainRedlineRow
            key={row.id}
            row={row}
            index={index}
            errors={errors}
            list="allow_domains"
            onChange={(next) => update((d) => ({ ...d, allow_domains: (d.allow_domains ?? []).map((r, i) => (i === index ? next : r)) }))}
            onRemove={() => update((d) => ({ ...d, allow_domains: (d.allow_domains ?? []).filter((_, i) => i !== index) }))}
          />
        ))}
        <Button
          size="xs"
          variant="outline"
          onClick={() =>
            update((d) => ({
              ...d,
              allow_domains: [...(d.allow_domains ?? []), { id: nextRowID((d.allow_domains ?? []).map((r) => r.id), 'a'), host: '' }],
            }))
          }
        >
          <Plus className="h-3.5 w-3.5" /> 加放行域名
        </Button>
      </div>

      {error && <Callout tone="destructive">{error}</Callout>}
      <Button size="xs" onClick={() => void save()} disabled={busy}>
        <Save className="h-3.5 w-3.5" /> {busy ? '保存中…' : '保存'}
      </Button>
    </div>
  )
}

function ActionSelect({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className="h-8 w-[6rem]" aria-label="动作">
        <span>{actionLabel(value)}</span>
      </SelectTrigger>
      <SelectContent>
        {REDLINE_ACTIONS.map((a) => (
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

function CommandRedlineRow({
  rule,
  index,
  errors,
  onChange,
  onRemove,
}: {
  rule: FenceCommand
  index: number
  errors: Map<string, string>
  onChange: (next: FenceCommand) => void
  onRemove: () => void
}) {
  const rowError = (col: string) => fieldError(errors, `commands[${index}].${col}`)
  return (
    <div className="space-y-1.5 rounded-lg border border-hairline p-2.5">
      <div className="grid items-start gap-2 md:grid-cols-[minmax(0,1fr)_7.5rem_2rem]">
        <Input
          className="h-8 font-mono text-ui"
          aria-label="命令正则"
          placeholder="永不执行（或先转人工）的命令正则"
          spellCheck={false}
          value={rule.pattern}
          onChange={(e) => onChange({ ...rule, pattern: e.target.value })}
        />
        <ActionSelect value={rule.action} onChange={(v) => onChange({ ...rule, action: v })} />
        <Button size="icon-sm" variant="ghost" aria-label={`删除命令红线 ${rule.id}`} onClick={onRemove}>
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
      <RowError message={rowError('id') ?? rowError('pattern') ?? rowError('action')} />
    </div>
  )
}

function DomainRedlineRow({
  row,
  index,
  errors,
  list,
  onChange,
  onRemove,
}: {
  row: FenceDomain
  index: number
  errors: Map<string, string>
  list: 'domains' | 'allow_domains'
  onChange: (next: FenceDomain) => void
  onRemove: () => void
}) {
  const rowError = (col: string) => fieldError(errors, `${list}[${index}].${col}`)
  return (
    <div className="space-y-1.5 rounded-lg border border-hairline p-2.5">
      <div className="grid items-start gap-2 md:grid-cols-[minmax(0,1fr)_2rem]">
        <Input
          className="h-8 font-mono text-ui"
          aria-label="域名或网段"
          placeholder="example.com 或 10.0.0.0/8"
          spellCheck={false}
          autoCapitalize="none"
          value={row.host}
          onChange={(e) => onChange({ ...row, host: e.target.value })}
        />
        <Button size="icon-sm" variant="ghost" aria-label={`删除域名行 ${row.id}`} onClick={onRemove}>
          <Trash2 className="h-3.5 w-3.5" />
        </Button>
      </div>
      <RowError message={rowError('id') ?? rowError('host')} />
    </div>
  )
}
