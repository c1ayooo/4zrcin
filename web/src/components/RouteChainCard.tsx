import { useEffect, useRef, useState } from 'react'
import { Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react'
import {
  Badge, Button, Callout, Dialog, DialogContent, DialogDescription, DialogFooter,
  DialogHeader, DialogTitle, Input, Select, SelectContent, SelectItem, SelectTrigger, useConfirm,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import type { AsyncState } from '@/lib/hooks'
import {
  appendConnection, appendKey, currentLine, offChainCurrent, removeConnection, removeKey, routeGroups,
  startView, updateConnectionBody, updateKeyBody, usableCount, wantsAddSupplier,
  type RouteGroup, type RouteKeyRow,
} from '@/lib/llm-route'
import type { SettingsView, LlmRouteConnection, LlmRouteView, LlmRouteWrite } from '@/lib/types.ts'

/** 连接校验门：保存前先探测候选参数，探测可用才放行；任何字段变更都使
 *  已通过的校验失效。探测失败是 200 里的 available=false（一个答案），只有
 *  真正的传输错误才进 catch。 */
function useCheckGate() {
  const [state, setState] = useState<{ checking: boolean; error: string; passed: boolean }>({
    checking: false, error: '', passed: false,
  })
  async function check(body: NonNullable<Parameters<typeof api.checkModel>[0]>): Promise<boolean> {
    setState({ checking: true, error: '', passed: false })
    try {
      const probe = await api.checkModel(body)
      if (probe.available) {
        setState({ checking: false, error: '', passed: true })
        return true
      }
      setState({ checking: false, error: probe.error || '连接校验未通过，请检查接口地址、模型名称与 Key。', passed: false })
      return false
    } catch (e) {
      setState({ checking: false, error: `连接校验失败：${e instanceof Error ? e.message : String(e)}`, passed: false })
      return false
    }
  }
  const clear = () =>
    setState((s) => (s.checking || s.error || s.passed ? { checking: false, error: '', passed: false } : s))
  return { checking: state.checking, error: state.error, passed: state.passed, check, clear }
}

/** 校验请求体：候选字段优先，留空字段由服务端按 connection_id 指向的已存
 *  记录补全（含它的 Key）；api_key 留空且无 connection_id 时服务端用生效 Key
 *  兜底（新记录继承语义）。 */
function candidateBody(f: { connectionID?: string; baseURL: string; model: string; provider?: string; apiKey?: string }) {
  return {
    ...(f.connectionID ? { connection_id: f.connectionID } : {}),
    base_url: f.baseURL,
    model: f.model,
    ...(f.provider ? { provider: f.provider } : {}),
    ...(f.apiKey ? { api_key: f.apiKey } : {}),
  }
}

/** 一家供应商的表单字段（数值已解析，apiKey 仅新建带）。 */
export interface RecordFields {
  label: string
  baseURL: string
  model: string
  provider: string
  contextWindow?: number
  maxTokens?: number
  apiKey?: string
}

interface RecordFormInitial {
  label: string
  baseURL: string
  model: string
  provider: string
  contextWindow: string
  maxTokens: string
}

/**
 * 设置页的 LLM 供应商卡。路由数据由设置页统一读（AsyncState 注入）：
 *  - 链上还没有 Key：起始态——表单预填当前生效连接（GET /api/settings），
 *    保存体是 startView(草稿字段, 主号, 供应商名, Key?)：第一条记录直接落进
 *    路由文档，Key 留空由服务端继承当前生效的 Key。
 *  - 链上已有 Key：每家供应商一张卡（家 + 它的 Key），网格一行两个；标题行
 *    的「添加供应商」打开对话框（appendConnection，新供应商排在链尾），深链
 *    ?add=supplier 自动打开一次。模型字段的保存由路由 API 接管，不再向
 *    /api/settings 发模型字段。
 * 所有保存路径都先过连接校验门（useCheckGate）：探测可用才放行。
 * 当前用哪把 Key、冷却到几点，是运行态：项目页头的切换面板里看与改。
 */
export function RouteChainCard({ route, settings }: {
  route: AsyncState<LlmRouteView>
  settings: AsyncState<SettingsView>
}) {
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  // 出现过的 id 全部记下：删除后不复用（写体 id 唯一且保存后不变）。
  const seenKeys = useRef(new Set<string>())
  const seenConnections = useRef(new Set<string>())
  useEffect(() => {
    if (!route.data) return
    for (const k of route.data.keys) seenKeys.current.add(k.id)
    for (const c of route.data.connections) seenConnections.current.add(c.id)
  }, [route.data])
  // 深链 ?add=supplier（页头面板的「添加供应商」跳过来）：打开一次对话框，
  // 随即用 replaceState 把参数摘掉——刷新不再弹出。
  useEffect(() => {
    if (!wantsAddSupplier(window.location.search)) return
    setAddOpen(true)
    const url = new URL(window.location.href)
    url.searchParams.delete('add')
    window.history.replaceState(window.history.state, '', url)
  }, [])

  async function run(body: LlmRouteWrite, what: string) {
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.saveLlmRoute(body)
      await route.reload()
      setNotice(`${what}已保存。`)
    } catch (e) {
      setError(`${what}失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  // 休眠是操作员在 harness 侧改了模型连接：接管需要显式确认（服务端 Readopt）。
  // 请求入队即返回；刷新一次拿到排队后的状态，切换确认由后续轮询补齐。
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

  // 起始态的第一条记录：草稿字段直接写进路由文档，第一个号继承当前生效 Key。
  function saveFirst(fields: RecordFields) {
    const body = startView(
      {
        base_url: fields.baseURL,
        model: fields.model,
        provider: fields.provider || undefined,
        ...(fields.contextWindow !== undefined ? { context_window: fields.contextWindow } : {}),
        ...(fields.maxTokens !== undefined ? { max_tokens: fields.maxTokens } : {}),
        configured: settings.data?.configured ?? false,
      },
      '主号',
      fields.label,
      fields.apiKey || undefined,
    )
    void run(body, '保存供应商')
  }

  const view = route.data
  if (route.error) {
    return (
      <Panel title="LLM 供应商">
        <Callout tone="destructive">读取失败：{route.error}</Callout>
        <Button size="xs" variant="outline" className="mt-2" onClick={route.reload}>重试</Button>
      </Panel>
    )
  }
  if (!view) {
    return (
      <Panel title="LLM 供应商">
        <p className="text-body text-ink-3" aria-busy="true">读取中…</p>
      </Panel>
    )
  }

  const callouts = (
    <div aria-live="polite" className="space-y-2">
      {error && <Callout tone="destructive">{error}</Callout>}
      {notice && <Callout tone="success">{notice}</Callout>}
      {view.run.dormant && (
        <Callout tone="warning">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{view.run.dormant}</span>
            {/* 前提不满足时在线下发不可能发生：不给一个注定 409 的按钮。 */}
            {!view.run.precondition && (
              <Button
                size="sm"
                variant="outline"
                disabled={busy}
                title={`用链上选中的号接管当前连接${view.current.model ? `（${view.current.model}）` : ''}`}
                onClick={() => void readopt()}
              >
                <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" /> 重新采用
              </Button>
            )}
          </div>
        </Callout>
      )}
      {view.run.precondition && <Callout tone="info">在线切换不可用：{view.run.precondition}。改动仍会保存，下次满足条件时生效。</Callout>}
      {view.run.pending_key && <Callout tone="warning">有一个切换待应用，巡检会自动重试。</Callout>}
    </div>
  )

  // 起始态：还没有任何供应商。
  if (view.keys.length === 0) {
    return (
      <Panel title="LLM 供应商" bodyClassName="space-y-3">
        {callouts}
        {settings.error ? (
          <Callout tone="destructive">读取失败：{settings.error}</Callout>
        ) : !settings.data ? (
          <p className="text-body text-ink-3" aria-busy="true">读取当前生效连接…</p>
        ) : (
          <RecordForm
            mode="create"
            busy={busy}
            initial={{
              label: '默认',
              baseURL: settings.data.base_url,
              model: settings.data.model,
              provider: settings.data.provider ?? '',
              contextWindow: settings.data.context_window !== undefined ? String(settings.data.context_window) : '',
              maxTokens: settings.data.max_tokens !== undefined ? String(settings.data.max_tokens) : '',
            }}
            onSave={saveFirst}
          />
        )}
        <p className="text-caption text-ink-3">
          还没有供应商：表单预填了当前生效连接。填好地址与模型后先校验连接，校验通过才能保存；Key 留空则继承当前生效的 Key。
        </p>
      </Panel>
    )
  }

  const groups = routeGroups(view)
  const offChain = offChainCurrent(view)
  const currentConnectionID = view.keys.find((k) => k.id === view.current.key_id)?.connection_id
  return (
    <Panel
      title="LLM 供应商"
      extra={
        <div className="flex items-center gap-2">
          {view.run.dormant && <Badge size="sm" variant="warning">路由休眠</Badge>}
          {view.run.precondition && <Badge size="sm" variant="muted">仅记录</Badge>}
          <Badge size="sm" variant={view.current.configured ? 'success' : 'muted'}>
            {view.current.configured ? '已配置' : '未配置'}
          </Badge>
          <Button size="sm" onClick={() => setAddOpen(true)}>添加供应商</Button>
        </div>
      }
      bodyClassName="p-0"
    >
      <div className="space-y-3 px-3 py-3">
        {callouts}
        {/* 只读的当前生效行：<备注> · <记录> · <模型>。切换在项目页头的面板里做。 */}
        <p className="text-caption text-ink-2" data-testid="route-chain-current">
          当前生效：<span className="zrcin-mono text-ink">{currentLine(view)}</span>
          {view.run.last_switch && <span className="text-ink-3"> · 上次切换 {view.run.last_switch}</span>}
        </p>
        {offChain && (
          <div className="zrcin-inset space-y-1 rounded-lg px-3 py-2" data-testid="route-offchain-current">
            <p className="text-caption text-ink-3">当前生效连接不在路由链上</p>
            <dl className="grid gap-x-4 gap-y-1 sm:grid-cols-2">
              <ConfigRow label="接口地址" value={view.current.base_url} />
              <ConfigRow label="模型" value={view.current.model} />
              <ConfigRow label="协议" value={view.current.provider} />
              <ConfigRow label="Key" value={view.current.key_hint} />
            </dl>
          </div>
        )}
      </div>
      <div className="grid items-stretch gap-4 border-t border-hairline p-3 @3xl:grid-cols-2">
        {groups.map((group) => (
          <RecordCard
            key={group.connection.id}
            group={group}
            current={group.connection.id === currentConnectionID}
            busy={busy}
            onEdit={(fields) => void run(updateConnectionBody(view, group.connection.id, fields), '编辑供应商')}
            onDelete={() => void run(removeConnection(view, group.connection.id), '删除供应商')}
            onEditKey={(keyID, patch) => void run(updateKeyBody(view, keyID, patch), '编辑 Key')}
            onDeleteKey={(keyID) => void run(removeKey(view, keyID), '删除 Key')}
            onAddKey={(label, apiKey) =>
              void run(appendKey(view, { connectionId: group.connection.id, label, apiKey }, seenKeys.current), '添加 Key')}
          />
        ))}
      </div>
      <div className="border-t border-hairline px-3 py-2.5">
        <p className="text-caption text-ink-3">
          {groups.length} 家供应商 · {view.keys.length} 个 Key · {usableCount(view)} 个可用
        </p>
      </div>
      {addOpen && (
        <SupplierDialog
          view={view}
          avoid={new Set([...seenKeys.current, ...seenConnections.current])}
          busy={busy}
          reload={route.reload}
          onSaved={() => {
            setAddOpen(false)
            setNotice('供应商已保存。')
          }}
          onCancel={() => setAddOpen(false)}
        />
      )}
    </Panel>
  )
}

/** 只读配置行：字段名 + 值。空值不占位（协议/代理/Key 都可能没配）。 */
function ConfigRow({ label, value }: { label: string; value?: string }) {
  if (!value) return null
  return (
    <div className="flex gap-2 text-caption">
      <dt className="shrink-0 text-ink-3">{label}</dt>
      <dd className="zrcin-mono zrcin-break min-w-0 text-ink-2">{value}</dd>
    </div>
  )
}

/** 一家供应商的卡：名称 + 字段清单 + Key 列表 + 再添一把 Key。编辑/删除只动这家。 */
function RecordCard({ group, current, busy, onEdit, onDelete, onEditKey, onDeleteKey, onAddKey }: {
  group: RouteGroup
  /** 这条记录正带着当前生效的号。 */
  current: boolean
  busy: boolean
  onEdit: (fields: RecordFields) => void
  onDelete: () => void
  onEditKey: (keyID: string, patch: { label?: string; apiKey?: string }) => void
  onDeleteKey: (keyID: string) => void
  onAddKey: (label: string, apiKey: string) => void
}) {
  const confirm = useConfirm()
  const c = group.connection
  const [editing, setEditing] = useState(false)
  const [editingKey, setEditingKey] = useState<string | null>(null)
  const fields = [
    { label: '接口地址', value: c.base_url },
    { label: '模型', value: c.model },
    ...(c.provider ? [{ label: '协议', value: c.provider }] : []),
    ...(c.context_window !== undefined ? [{ label: '上下文窗口', value: String(c.context_window) }] : []),
    ...(c.max_tokens !== undefined ? [{ label: '输出上限', value: String(c.max_tokens) }] : []),
  ]
  return (
    <div className="zrcin-inset flex flex-col gap-2 rounded-lg p-3" data-testid="route-record">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="text-h4 text-ink">{c.label}</h4>
        {current && <Badge size="sm" variant="success">当前生效</Badge>}
        {c.disabled && <Badge size="sm" variant="muted">已停用</Badge>}
        <span className="ml-auto flex shrink-0 items-center">
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={`编辑供应商 ${c.label}`}
            title="改这家供应商的地址、模型等字段"
            disabled={busy}
            onClick={() => setEditing((v) => !v)}
          >
            <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={`删除供应商 ${c.label}`}
            className="text-destructive"
            disabled={busy}
            onClick={() => {
              void confirm({
                title: `删除供应商 ${c.label}？`,
                description: '该供应商及其全部 Key 离开路由。路由至少要有一把 Key，删除最后一家供应商会被拒绝。',
                destructive: true,
              }).then((ok) => {
                if (ok) onDelete()
              })
            }}
          >
            <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </span>
      </div>
      {editing && (
        <RecordForm
          mode="edit"
          connection={c}
          busy={busy}
          initial={{
            label: c.label,
            baseURL: c.base_url,
            model: c.model,
            provider: c.provider ?? '',
            contextWindow: c.context_window !== undefined ? String(c.context_window) : '',
            maxTokens: c.max_tokens !== undefined ? String(c.max_tokens) : '',
          }}
          onCancel={() => setEditing(false)}
          onSave={(f) => {
            setEditing(false)
            onEdit(f)
          }}
        />
      )}
      <dl className="space-y-1">
        {fields.map((f) => (
          <div key={f.label} className="flex gap-2 text-caption">
            <dt className="shrink-0 text-ink-3">{f.label}</dt>
            <dd className="zrcin-mono zrcin-break min-w-0 text-ink-2">{f.value}</dd>
          </div>
        ))}
      </dl>
      <ul role="list" className="space-y-1">
        {group.rows.map((row) => (
          <li
            key={row.key.id}
            role="listitem"
            aria-current={row.state === 'current' ? 'true' : undefined}
            className={cn('zrcin-hover-row rounded-lg px-2 py-1.5', row.state === 'disabled' && 'opacity-55')}
          >
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="min-w-0 truncate text-ui font-medium text-ink">{row.key.label}</span>
              <span className="zrcin-mono text-[11px] text-ink-3">{row.key.hint}</span>
              {row.state === 'current' && <Badge size="sm">当前</Badge>}
              {row.pin === 'manual' && (
                <Badge size="sm" variant="outline" title="手动指定的号；被拒后照常冷却并顺延">手动</Badge>
              )}
              {row.pin === 'strict' && (
                <Badge size="sm" variant="outline" title="严格钉住：失败只冷却该号，不顺延">严格</Badge>
              )}
              {row.state === 'cooldown' && (
                <Badge size="sm" variant="warning" title={row.lastError || undefined}>
                  冷却 {row.cooldownLabel}
                </Badge>
              )}
              {row.state === 'disabled' && <Badge size="sm" variant="muted">已停用</Badge>}
              <span className="ml-auto flex shrink-0 items-center">
                <Button
                  size="icon-xs"
                  variant="ghost"
                  aria-label={`编辑 Key ${row.key.label}`}
                  disabled={busy}
                  onClick={() => setEditingKey((id) => (id === row.key.id ? null : row.key.id))}
                >
                  <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                <Button
                  size="icon-xs"
                  variant="ghost"
                  aria-label={`删除 ${row.key.label}`}
                  className="text-destructive"
                  disabled={busy}
                  onClick={() => {
                    void confirm({
                      title: `删除 Key ${row.key.label}？`,
                      description: '该 Key 离开链，其余 Key 按当前顺序继续。',
                      destructive: true,
                    }).then((ok) => {
                      if (ok) onDeleteKey(row.key.id)
                    })
                  }}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </span>
            </div>
            {editingKey === row.key.id && (
              <KeyEditForm
                row={row}
                busy={busy}
                onCancel={() => setEditingKey(null)}
                onSave={(patch) => {
                  setEditingKey(null)
                  onEditKey(row.key.id, patch)
                }}
              />
            )}
          </li>
        ))}
      </ul>
      <AddKeyForm connection={c} busy={busy} onAdd={onAddKey} />
    </div>
  )
}

/** 供应商表单：新建（起始态第一家）与编辑（已有供应商的连接字段）共用。
 *  保存前先过连接校验门：探测不可用不放行；字段一变，已通过的校验失效。 */
type RecordFormProps =
  | { mode: 'create'; initial: RecordFormInitial; busy: boolean; onSave: (fields: RecordFields) => void }
  | {
      mode: 'edit'
      connection: LlmRouteConnection
      initial: RecordFormInitial
      busy: boolean
      onCancel: () => void
      onSave: (fields: RecordFields) => void
    }

function RecordForm(props: RecordFormProps) {
  const { mode, initial, busy, onSave } = props
  const [draft, setDraft] = useState({ ...initial, apiKey: '' })
  const [problem, setProblem] = useState('')
  const gate = useCheckGate()
  const set = (key: keyof typeof draft, value: string) => {
    setDraft((c) => ({ ...c, [key]: value }))
    setProblem('')
    gate.clear()
  }
  async function save() {
    if (busy || gate.checking) return
    const context = optionalInt(draft.contextWindow)
    const tokens = optionalInt(draft.maxTokens)
    if (context === 'invalid' || tokens === 'invalid') {
      setProblem('上下文窗口与输出上限必须是非负整数。')
      return
    }
    const label = draft.label.trim()
    const baseURL = draft.baseURL.trim()
    const model = draft.model.trim()
    if (!label || !baseURL || !model) {
      setProblem('供应商名称、接口地址与模型名称必填。')
      return
    }
    const fields: RecordFields = {
      label,
      baseURL,
      model,
      provider: draft.provider.trim(),
      ...(context !== undefined ? { contextWindow: context } : {}),
      ...(tokens !== undefined ? { maxTokens: tokens } : {}),
      ...(mode === 'create' && draft.apiKey.trim() ? { apiKey: draft.apiKey.trim() } : {}),
    }
    const ok = await gate.check(candidateBody({
      ...(props.mode === 'edit' ? { connectionID: props.connection.id } : {}),
      baseURL,
      model,
      ...(fields.provider ? { provider: fields.provider } : {}),
      ...(fields.apiKey ? { apiKey: fields.apiKey } : {}),
    }))
    if (!ok) return
    onSave(fields)
  }
  const locked = busy || gate.checking
  const fieldLabel = 'block text-ui font-medium text-ink-2'
  return (
    <div
      className="zrcin-inset space-y-2 rounded-lg p-3"
      data-testid={mode === 'create' ? 'record-form-create' : 'record-form-edit'}
    >
      <div className="grid gap-2 sm:grid-cols-2">
        <label className="space-y-1">
          <span className={fieldLabel}>供应商名称</span>
          <Input className="h-8" aria-label="供应商名称" value={draft.label} onChange={(e) => set('label', e.target.value)} placeholder="如 A 家" />
        </label>
        <label className="space-y-1">
          <span className={fieldLabel}>模型名称</span>
          <Input className="h-8" aria-label="模型名称" autoComplete="off" spellCheck={false} autoCapitalize="none" value={draft.model} onChange={(e) => set('model', e.target.value)} placeholder="网关暴露的模型" />
        </label>
        <label className="space-y-1">
          <span className={fieldLabel}>接口地址</span>
          <Input className="h-8" aria-label="接口地址" inputMode="url" autoComplete="url" spellCheck={false} autoCapitalize="none" value={draft.baseURL} onChange={(e) => set('baseURL', e.target.value)} placeholder="http://127.0.0.1:4000/v1" />
        </label>
        <label className="space-y-1">
          <span className={fieldLabel}>协议（可空）</span>
          <Select value={draft.provider || '__none__'} onValueChange={(v) => set('provider', v === '__none__' ? '' : v)}>
            <SelectTrigger className="h-8" aria-label="协议">
              <span>{draft.provider || '由引擎推断'}</span>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__none__">由引擎推断</SelectItem>
              <SelectItem value="openai">openai</SelectItem>
              <SelectItem value="anthropic">anthropic</SelectItem>
            </SelectContent>
          </Select>
        </label>
        <label className="space-y-1">
          <span className={fieldLabel}>上下文窗口（可选）</span>
          <Input className="h-8" inputMode="numeric" aria-label="上下文窗口" value={draft.contextWindow} onChange={(e) => set('contextWindow', e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className={fieldLabel}>输出上限（可选）</span>
          <Input className="h-8" inputMode="numeric" aria-label="输出上限" value={draft.maxTokens} onChange={(e) => set('maxTokens', e.target.value)} />
        </label>
        {mode === 'create' && (
          <label className="space-y-1 sm:col-span-2">
            <span className={fieldLabel}>API Key（可空）</span>
            <Input
              className="h-8"
              type="password"
              autoComplete="off"
              aria-label="API Key"
              placeholder="留空则继承当前生效的 Key"
              value={draft.apiKey}
              onChange={(e) => set('apiKey', e.target.value)}
            />
          </label>
        )}
      </div>
      {problem && <Callout tone="destructive">{problem}</Callout>}
      <div aria-live="polite" className="space-y-2">
        {gate.checking && <Callout tone="info">连接校验中…</Callout>}
        {gate.error && <Callout tone="destructive">{gate.error}</Callout>}
        {gate.passed && !gate.error && <Callout tone="success">连接校验通过，可以保存。</Callout>}
      </div>
      <div className="flex gap-1.5">
        {mode === 'edit' && (
          <Button size="sm" variant="outline" className="flex-1" onClick={props.onCancel} disabled={locked}>取消</Button>
        )}
        <Button size="sm" className="flex-1" disabled={locked} aria-busy={gate.checking} onClick={() => void save()}>
          {gate.checking ? '校验中…' : mode === 'create' ? '校验并保存' : '保存'}
        </Button>
      </div>
    </div>
  )
}

/** 行内编辑一把 Key：备注；密钥留空 = 保留已存值。换 Key 要先过校验门。 */
function KeyEditForm({ row, busy, onCancel, onSave }: {
  row: RouteKeyRow
  busy: boolean
  onCancel: () => void
  onSave: (patch: { label?: string; apiKey?: string }) => void
}) {
  const [label, setLabel] = useState(row.key.label)
  const [apiKey, setApiKey] = useState('')
  const gate = useCheckGate()
  async function save() {
    if (busy || gate.checking) return
    const trimmed = apiKey.trim()
    if (trimmed) {
      const ok = await gate.check({ connection_id: row.key.connection_id, api_key: trimmed })
      if (!ok) return
    }
    onSave({ label: label.trim(), apiKey: trimmed })
  }
  return (
    <div className="zrcin-inset mt-2 space-y-1.5 rounded-lg p-2.5">
      <Input
        className="h-8"
        aria-label={`编辑 ${row.key.label} 备注`}
        value={label}
        onChange={(e) => { setLabel(e.target.value); gate.clear() }}
      />
      <Input
        className="h-8"
        type="password"
        autoComplete="off"
        aria-label={`更换 ${row.key.label} 的 Key`}
        placeholder="留空保留已存 Key"
        value={apiKey}
        onChange={(e) => { setApiKey(e.target.value); gate.clear() }}
      />
      <div aria-live="polite" className="space-y-1.5">
        {gate.checking && <Callout tone="info">连接校验中…</Callout>}
        {gate.error && <Callout tone="destructive">{gate.error}</Callout>}
      </div>
      <div className="flex gap-1.5">
        <Button size="sm" variant="outline" className="flex-1" onClick={onCancel} disabled={busy || gate.checking}>取消</Button>
        <Button
          size="sm"
          className="flex-1"
          disabled={busy || gate.checking || !label.trim()}
          aria-busy={gate.checking}
          onClick={() => void save()}
        >
          {gate.checking ? '校验中…' : '保存'}
        </Button>
      </div>
    </div>
  )
}

/** 给一家供应商再添一把 Key（只作用于本卡这家）：新 Key 必须带密钥，且先过
 *  校验门（按这家供应商的已存字段补全探测）。 */
function AddKeyForm({ connection, busy, onAdd }: {
  connection: LlmRouteConnection
  busy: boolean
  onAdd: (label: string, apiKey: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [label, setLabel] = useState('')
  const [apiKey, setApiKey] = useState('')
  const gate = useCheckGate()
  async function submit() {
    if (busy || gate.checking) return
    const ok = await gate.check({ connection_id: connection.id, api_key: apiKey.trim() })
    if (!ok) return
    onAdd(label.trim(), apiKey.trim())
    setOpen(false)
    setLabel('')
    setApiKey('')
  }
  if (!open) {
    return (
      <Button size="sm" variant="outline" className="self-start" disabled={busy} onClick={() => setOpen(true)}>
        <Plus className="h-4 w-4" aria-hidden="true" /> 再添一把 Key
      </Button>
    )
  }
  const can = Boolean(label.trim() && apiKey.trim())
  return (
    <div className="zrcin-inset space-y-2 rounded-lg p-3">
      <Input
        className="h-8"
        aria-label="Key 备注"
        placeholder="Key 备注，如 A2"
        value={label}
        onChange={(e) => { setLabel(e.target.value); gate.clear() }}
      />
      <Input
        className="h-8"
        type="password"
        autoComplete="off"
        aria-label="新 Key 的 API Key"
        placeholder="API Key（必填）"
        value={apiKey}
        onChange={(e) => { setApiKey(e.target.value); gate.clear() }}
      />
      <div aria-live="polite" className="space-y-1.5">
        {gate.checking && <Callout tone="info">连接校验中…</Callout>}
        {gate.error && <Callout tone="destructive">{gate.error}</Callout>}
      </div>
      <div className="flex gap-1.5">
        <Button size="sm" variant="outline" className="flex-1" onClick={() => { setOpen(false); gate.clear() }} disabled={busy || gate.checking}>
          取消
        </Button>
        <Button
          size="sm"
          className="flex-1"
          disabled={busy || gate.checking || !can}
          aria-busy={gate.checking}
          onClick={() => void submit()}
        >
          {gate.checking ? '校验中…' : '添加'}
        </Button>
      </div>
    </div>
  )
}

/** 可选非负整数字段：空 = 不带；非数字 = 'invalid'。 */
function optionalInt(raw: string): number | undefined | 'invalid' {
  const t = raw.trim()
  if (!t) return undefined
  if (!/^\d+$/.test(t)) return 'invalid'
  return Number(t)
}

/** 「添加供应商」对话框的字段：供应商一组 + 它的第一把 Key。新供应商没有
 *  可继承的 Key，第一把必填。 */
export interface SupplierFields extends RecordFields {
  keyLabel: string
}

interface SupplierDraft {
  label: string
  baseURL: string
  model: string
  provider: string
  contextWindow: string
  maxTokens: string
  keyLabel: string
  apiKey: string
}

const emptySupplierDraft: SupplierDraft = {
  label: '', baseURL: '', model: '', provider: '', contextWindow: '', maxTokens: '', keyLabel: '主号', apiKey: '',
}

export interface SupplierFormProps {
  view: LlmRouteView
  /** 历史上出现过的 id（连接与 Key）：写体不复用已删除的 id。 */
  avoid: ReadonlySet<string>
  busy: boolean
  reload: () => void
  onSaved: () => void
  onCancel: () => void
  initial?: Partial<SupplierDraft>
}

/** 对话框表单体：独立导出，测试直接喂渲染，不经 Portal。保存路径：本地校验
 *  → 连接校验门（地址/模型/协议/Key 一起探测）→ appendConnection 写整份文档
 *  → PUT → 重新 GET。失败停在对话框内联反馈；成功交给 onSaved（父组件关对
 *  话框，以服务端返回为准回写）。 */
export function SupplierForm({ view, avoid, busy, reload, onSaved, onCancel, initial }: SupplierFormProps) {
  const [draft, setDraft] = useState<SupplierDraft>({ ...emptySupplierDraft, ...initial })
  const [problem, setProblem] = useState('')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const gate = useCheckGate()
  const set = (key: keyof SupplierDraft, value: string) => {
    setDraft((c) => ({ ...c, [key]: value }))
    setProblem('')
    setSaveError('')
    gate.clear()
  }
  async function save() {
    if (busy || saving || gate.checking) return
    const context = optionalInt(draft.contextWindow)
    const tokens = optionalInt(draft.maxTokens)
    if (context === 'invalid' || tokens === 'invalid') {
      setProblem('上下文窗口与输出上限必须是非负整数。')
      return
    }
    const label = draft.label.trim()
    const baseURL = draft.baseURL.trim()
    const model = draft.model.trim()
    const provider = draft.provider.trim()
    const keyLabel = draft.keyLabel.trim() || '主号'
    const apiKey = draft.apiKey.trim()
    if (!label || !baseURL || !model) {
      setProblem('供应商名称、接口地址与模型名称必填。')
      return
    }
    if (!apiKey) {
      setProblem('新供应商没有可继承的 Key：第一把 Key 必填。')
      return
    }
    const ok = await gate.check(candidateBody({ baseURL, model, ...(provider ? { provider } : {}), apiKey }))
    if (!ok) return
    setSaving(true)
    setSaveError('')
    try {
      await api.saveLlmRoute(appendConnection(view, {
        label,
        baseURL,
        provider,
        model,
        ...(context !== undefined ? { contextWindow: context } : {}),
        ...(tokens !== undefined ? { maxTokens: tokens } : {}),
        keyLabel,
        apiKey,
      }, avoid))
      await reload()
      onSaved()
    } catch (e) {
      setSaveError(`保存供应商失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setSaving(false)
    }
  }
  const locked = busy || saving || gate.checking
  const fieldLabel = 'block text-ui font-medium text-ink-2'
  return (
    <div className="space-y-3" data-testid="supplier-form">
      <fieldset className="min-w-0 space-y-2">
        <legend className="text-h4 text-ink">供应商</legend>
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="space-y-1">
            <span className={fieldLabel}>供应商名称</span>
            <Input className="h-8" aria-label="供应商名称" value={draft.label} onChange={(e) => set('label', e.target.value)} placeholder="如 B 家" />
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>模型名称</span>
            <Input className="h-8" aria-label="模型名称" autoComplete="off" spellCheck={false} autoCapitalize="none" value={draft.model} onChange={(e) => set('model', e.target.value)} placeholder="网关暴露的模型" />
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>接口地址</span>
            <Input className="h-8" aria-label="接口地址" inputMode="url" autoComplete="url" spellCheck={false} autoCapitalize="none" value={draft.baseURL} onChange={(e) => set('baseURL', e.target.value)} placeholder="http://127.0.0.1:4000/v1" />
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>协议（可空）</span>
            <Select value={draft.provider || '__none__'} onValueChange={(v) => set('provider', v === '__none__' ? '' : v)}>
              <SelectTrigger className="h-8" aria-label="协议">
                <span>{draft.provider || '由引擎推断'}</span>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__none__">由引擎推断</SelectItem>
                <SelectItem value="openai">openai</SelectItem>
                <SelectItem value="anthropic">anthropic</SelectItem>
              </SelectContent>
            </Select>
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>上下文窗口（可选）</span>
            <Input className="h-8" inputMode="numeric" aria-label="上下文窗口" value={draft.contextWindow} onChange={(e) => set('contextWindow', e.target.value)} />
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>输出上限（可选）</span>
            <Input className="h-8" inputMode="numeric" aria-label="输出上限" value={draft.maxTokens} onChange={(e) => set('maxTokens', e.target.value)} />
          </label>
        </div>
      </fieldset>
      <fieldset className="min-w-0 space-y-2">
        <legend className="text-h4 text-ink">第一把 Key</legend>
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="space-y-1">
            <span className={fieldLabel}>Key 备注</span>
            <Input className="h-8" aria-label="第一把 Key 备注" value={draft.keyLabel} onChange={(e) => set('keyLabel', e.target.value)} placeholder="主号" />
          </label>
          <label className="space-y-1">
            <span className={fieldLabel}>API Key（必填）</span>
            <Input
              className="h-8"
              type="password"
              autoComplete="off"
              aria-label="第一把 Key 的 API Key"
              value={draft.apiKey}
              onChange={(e) => set('apiKey', e.target.value)}
            />
          </label>
        </div>
      </fieldset>
      {problem && <Callout tone="destructive">{problem}</Callout>}
      <div aria-live="polite" className="space-y-2">
        {gate.checking && <Callout tone="info">连接校验中…</Callout>}
        {gate.error && <Callout tone="destructive">{gate.error}</Callout>}
        {gate.passed && !gate.error && <Callout tone="success">连接校验通过，可以保存。</Callout>}
        {saveError && <Callout tone="destructive">{saveError}</Callout>}
      </div>
      <div className="flex gap-1.5">
        <Button size="sm" variant="outline" className="flex-1" onClick={onCancel} disabled={locked}>取消</Button>
        <Button
          size="sm"
          className="flex-1"
          disabled={locked || !draft.apiKey.trim()}
          aria-busy={gate.checking || saving}
          onClick={() => void save()}
        >
          {gate.checking ? '校验中…' : saving ? '保存中…' : '校验并保存'}
        </Button>
      </div>
    </div>
  )
}

/** 「添加供应商」对话框：Esc/遮罩可关（卡片级请求进行中除外）。 */
export function SupplierDialog({ busy, onCancel, ...form }: Omit<SupplierFormProps, 'initial'>) {
  return (
    <Dialog open onOpenChange={(next) => { if (!next && !busy) onCancel() }}>
      <DialogContent className="max-h-[90dvh] max-w-[calc(100%-2rem)] overflow-y-auto overscroll-contain sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>添加供应商</DialogTitle>
          <DialogDescription>
            一家供应商加它的第一把 Key：先校验连接，通过才保存；新供应商排在链尾。
          </DialogDescription>
        </DialogHeader>
        <SupplierForm {...form} busy={busy} onCancel={onCancel} />
      </DialogContent>
    </Dialog>
  )
}
