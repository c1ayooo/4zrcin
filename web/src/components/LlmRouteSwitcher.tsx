import { useState } from 'react'
import { ArrowDown, ArrowUp, KeyRound, Lock, Plus, RefreshCw, Settings2, ShieldOff, RotateCcw } from 'lucide-react'
import {
  Badge, Button, Callout, Input, Popover, PopoverContent, PopoverTrigger,
  Select, SelectContent, SelectItem, SelectTrigger, Switch,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import {
  autoBody, pinBody, moveKey, routeGroups, strictBody, toggleKey, appendKey, hasChain, triggerLabel,
  type RouteGroup, type RouteKeyRow,
} from '@/lib/llm-route'
import type { LlmRouteView } from '@/lib/types.ts'

/**
 * 项目页头的账号链快捷切换（4zdesign/21；后端 cmd/zrcin/llm_route.go）。
 * 只要有账号链就渲染（hasChain：至少一把 Key）——没有链的部署页头与从前
 * 逐字节一致；只有一把时，面板里能做的是停用与「添加 Key」。
 * 点行 = 手动指定（下一次模型调用生效）；行内箭头只调本连接内的顺序；
 * 停用/恢复与「添加 Key」也在这里完成；连接字段（地址/模型）与添加另一家
 * 供应商在设置页里做（底部两个入口，「添加供应商」走 ?add=supplier 深链）。
 * 动作即发请求、以响应回写，没有草稿态；失败用内联 Callout，无 toast。
 */
export function LlmRouteSwitcher() {
  const route = usePoll(api.llmRoute, 15000)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const [adding, setAdding] = useState(false)

  if (!route.data || !hasChain(route.data)) return null
  const view = route.data

  async function run(body: Parameters<typeof api.saveLlmRoute>[0], what: string) {
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.saveLlmRoute(body)
      await route.reload()
    } catch (e) {
      setError(`${what}失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  // 休眠是操作员在 harness 侧改了模型连接：只有显式确认才允许链路接管
  //（服务端 Readopt）。切换请求入队即返回，确认看轮询到的 run。
  async function readopt() {
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.readoptLlmRoute()
      setNotice('已请求重新采用：链上当前号会接管并替换原连接，确认后状态更新。')
      await route.reload()
    } catch (e) {
      setError(`重新采用失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  const groups = routeGroups(view)
  const dormant = view.run.dormant
  const precondition = view.run.precondition
  const readonly = Boolean(dormant || precondition)

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          size="sm"
          variant={dormant ? 'outline' : 'ghost'}
          className="gap-1.5 px-3"
          aria-label={dormant ? '账号链休眠' : '切换 LLM 账号'}
          title={dormant || precondition || undefined}
        >
          <KeyRound className="h-4 w-4" aria-hidden="true" />
          <span className="whitespace-nowrap">{dormant ? '路由休眠' : triggerLabel(view)}</span>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 p-1.5">
        <div aria-live="polite" className="space-y-1 px-1.5 pb-1">
          {error && <Callout tone="destructive">{error}</Callout>}
          {notice && <Callout tone="success">{notice}</Callout>}
          {dormant && <Callout tone="warning">{dormant}</Callout>}
          {!dormant && precondition && <Callout tone="info">在线切换不可用：{precondition}</Callout>}
        </div>
        {dormant && !precondition && (
          <div className="px-1.5 pb-1">
            <Button
              size="sm"
              variant="outline"
              className="w-full justify-start"
              disabled={busy}
              title={`用链上选中的号接管当前连接${view.current.model ? `（${view.current.model}）` : ''}`}
              onClick={() => void readopt()}
            >
              <RefreshCw className="h-4 w-4" aria-hidden="true" /> 重新采用
            </Button>
          </div>
        )}
        <RouteList
          view={view}
          groups={groups}
          readonly={readonly || busy}
          onPin={(id) => void run(pinBody(view, id), '切换')}
          onAuto={() => void run(autoBody(view), '恢复自动')}
          onMove={(id, dir) => void run(moveKey(view, id, dir), '调序')}
          onToggle={(id, disabled) => void run(toggleKey(view, id, disabled), '停用')}
          onStrict={(on) => void run(strictBody(view, on), on ? '开启严格钉住' : '关闭严格钉住')}
        />
        {/* 添加 Key 是对操作员数据的管理，休眠或在线切换不可用时照样可做（服务端
            照常保存）；被挡住的只有切换类动作（见 readonly）。 */}
        <AddKeyInline
          view={view}
          busy={busy}
          onAdd={(entry) => void run(appendKey(view, entry), '添加 Key').then(() => setAdding(false))}
          adding={adding}
          onAdding={setAdding}
        />
        <div className="mt-1 border-t border-hairline px-1.5 pt-1.5">
          <Button
            size="sm"
            variant="ghost"
            className="w-full justify-start"
            onClick={() => {
              window.location.assign('/g/?view=settings&tab=model&add=supplier')
            }}
          >
            <Plus className="h-4 w-4" aria-hidden="true" /> 添加供应商
          </Button>
          <Button
            size="sm"
            variant="ghost"
            className="w-full justify-start"
            onClick={() => {
              window.location.assign('/g/?view=settings&tab=model')
            }}
            title="改某一家的地址与模型"
          >
            <Settings2 className="h-4 w-4" aria-hidden="true" /> 管理账号
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  )
}

/** 面板主体：按家分组的链。独立导出，测试直接喂文档渲染，不经 Portal。 */
export function RouteList(props: {
  view: LlmRouteView
  groups: RouteGroup[]
  readonly: boolean
  onPin: (id: string) => void
  onAuto: () => void
  onMove: (id: string, dir: -1 | 1) => void
  onToggle: (id: string, disabled: boolean) => void
  onStrict: (on: boolean) => void
}) {
  const { view, groups, readonly, onPin, onAuto, onMove, onToggle, onStrict } = props
  return (
    <div role="list" aria-label="LLM 账号链">
      {groups.map((group) => (
        <div key={group.connection.id} className="px-1.5 py-1">
          <p className="text-[11px] leading-4 text-ink-3">
            {group.connection.label}
            <span className="zrcin-mono"> · {group.connection.model}</span>
            {group.connection.disabled && <span>（已停用）</span>}
          </p>
          <ul role="list" className="mt-0.5">
            {group.rows.map((row, index) => (
              <KeyRowItem
                key={row.key.id}
                row={row}
                index={index}
                total={group.rows.length}
                pinned={view.pinned === row.key.id}
                readonly={readonly}
                onPin={onPin}
                onMove={onMove}
                onToggle={onToggle}
              />
            ))}
          </ul>
        </div>
      ))}
      {view.pinned && (
        <div className="space-y-1 border-t border-hairline px-1.5 pt-1.5">
          <Button size="sm" variant="ghost" className="w-full justify-start" onClick={onAuto} disabled={readonly}>
            <RotateCcw className="h-4 w-4" aria-hidden="true" /> 恢复自动
          </Button>
          <label className="flex items-center justify-between gap-2 px-1 py-1 text-caption text-ink-2">
            <span className="inline-flex items-center gap-1.5">
              <Lock className="h-3.5 w-3.5" aria-hidden="true" /> 严格钉住
            </span>
            <Switch
              checked={Boolean(view.strict_pin)}
              disabled={readonly}
              onCheckedChange={onStrict}
              aria-label="严格钉住：失败只冷却该号，不顺延到下一个"
            />
          </label>
          {view.strict_pin && (
            <p className="px-1 pb-1 text-[11px] leading-4 text-ink-3">
              该号被拒或限流时只冷却它：凭据类照旧暂停项目，不会自动换号。
            </p>
          )}
        </div>
      )}
    </div>
  )
}

function KeyRowItem(props: {
  row: RouteKeyRow
  index: number
  total: number
  pinned: boolean
  readonly: boolean
  onPin: (id: string) => void
  onMove: (id: string, dir: -1 | 1) => void
  onToggle: (id: string, disabled: boolean) => void
}) {
  const { row, index, total, pinned, readonly, onPin, onMove, onToggle } = props
  const isCurrent = row.state === 'current'
  const title = [row.lastError, row.state === 'cooldown' ? `冷却至 ${row.cooldownLabel}` : '']
    .filter(Boolean)
    .join('；')
  return (
    <li
      role="listitem"
      aria-current={isCurrent ? 'true' : undefined}
      className={cn(
        'zrcin-hover-row -mx-1 flex items-center gap-1.5 rounded-lg px-1 py-1',
        row.state === 'disabled' && 'opacity-55',
      )}
    >
      <span className="zrcin-mono w-4 text-center text-[11px] text-ink-3">{index + 1}</span>
      <button
        type="button"
        className="min-w-0 flex-1 truncate rounded-md px-1 py-0.5 text-left text-ui text-ink hover:bg-surface-2/70 disabled:cursor-default disabled:opacity-40"
        onClick={() => onPin(row.key.id)}
        disabled={readonly || isCurrent || row.state === 'disabled'}
        title={title || undefined}
      >
        {row.key.label} <span className="zrcin-mono text-[11px] text-ink-3">{row.key.hint}</span>
      </button>
      {isCurrent && <Badge size="sm">当前</Badge>}
      {row.state === 'cooldown' && (
        <Badge size="sm" variant="warning" title={title}>
          冷却 {row.cooldownLabel}
        </Badge>
      )}
      {row.state === 'disabled' && <Badge size="sm" variant="muted">已停用</Badge>}
      {pinned && !isCurrent && (
        <Badge size="sm" variant="outline" title="手动指定的号；被拒后照常冷却并顺延">
          手动
        </Badge>
      )}
      <span className="flex shrink-0 items-center">
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label={`上移 ${row.key.label}`}
          title={index === 0 ? '已是本家第一个' : '上移（只在本家内）'}
          disabled={readonly || index === 0 || row.state === 'disabled'}
          onClick={() => onMove(row.key.id, -1)}
        >
          <ArrowUp className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label={`下移 ${row.key.label}`}
          title={index === total - 1 ? '已是本家最后一个' : '下移（只在本家内）'}
          disabled={readonly || index === total - 1 || row.state === 'disabled'}
          onClick={() => onMove(row.key.id, 1)}
        >
          <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label={row.state === 'disabled' ? `恢复 ${row.key.label}` : `停用 ${row.key.label}`}
          title={row.state === 'disabled' ? '恢复参与轮换' : '停用（保留 Key，离开链）'}
          disabled={readonly}
          onClick={() => onToggle(row.key.id, row.state !== 'disabled')}
        >
          <ShieldOff className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      </span>
    </li>
  )
}

/** 面板内直接新建 Key：选家、起名、贴 Key，保存即入链。 */
function AddKeyInline(props: {
  view: LlmRouteView
  busy: boolean
  adding: boolean
  onAdding: (next: boolean) => void
  onAdd: (entry: { connectionId: string; label: string; apiKey: string }) => void
}) {
  const { view, busy, adding, onAdding, onAdd } = props
  const open = adding
  const connections = view.connections.filter((c) => !c.disabled)
  const [connectionID, setConnectionID] = useState('')
  const [label, setLabel] = useState('')
  const [apiKey, setApiKey] = useState('')
  const chosen = connectionID || connections[0]?.id || ''
  if (!open) {
    return (
      <div className="border-t border-hairline px-1.5 pt-1.5">
        <Button size="sm" variant="ghost" className="w-full justify-start" onClick={() => onAdding(true)}>
          <Plus className="h-4 w-4" aria-hidden="true" /> 添加 Key
        </Button>
      </div>
    )
  }
  const canSave = Boolean(chosen && label.trim() && apiKey.trim())
  return (
    <div className="space-y-1.5 border-t border-hairline px-1.5 pt-1.5">
      <Select value={chosen} onValueChange={setConnectionID}>
        <SelectTrigger aria-label="选择所属家" className="h-8">
          <span>{connections.find((c) => c.id === chosen)?.label ?? '选择家'}</span>
        </SelectTrigger>
        <SelectContent>
          {connections.map((c) => (
            <SelectItem key={c.id} value={c.id}>
              {c.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Input
        className="h-8"
        aria-label="Key 备注"
        placeholder="Key 备注，如 A2"
        value={label}
        onChange={(e) => setLabel(e.target.value)}
      />
      <Input
        className="h-8"
        type="password"
        aria-label="API Key"
        placeholder="API Key"
        autoComplete="off"
        value={apiKey}
        onChange={(e) => setApiKey(e.target.value)}
      />
      <div className="flex gap-1.5">
        <Button
          size="sm"
          variant="outline"
          className="flex-1"
          onClick={() => onAdding(false)}
          disabled={busy}
        >
          取消
        </Button>
        <Button
          size="sm"
          className="flex-1"
          disabled={busy || !canSave}
          aria-busy={busy}
          onClick={() => onAdd({ connectionId: chosen, label: label.trim(), apiKey: apiKey.trim() })}
        >
          添加
        </Button>
      </div>
    </div>
  )
}
