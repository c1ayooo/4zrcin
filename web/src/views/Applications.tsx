import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Check,
  Copy,
  Plus,
  RefreshCw,
  TriangleAlert,
  Trash2,
} from 'lucide-react'
import { Badge, Button, Callout, Chip, Field, Input, Textarea } from '@cyber/ui'
import { Page, Panel, PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { api } from '@/lib/api'
import { useCopyFeedback } from '@/lib/use-copy-feedback'
import { useLoad, type AsyncState } from '@/lib/hooks'
import { blankMcpRow, buildMcpServers, mcpFormRows, mcpShareJSON, type McpFormField, type McpFormProblem, type McpFormRow } from '@/lib/mcp-form'
import { settingsApplyNotice, settingsModelPayload } from '@/lib/settings'
import type { SettingsView } from '@/lib/types'
import { Skills } from '@/views/Skills'
import { ToolDirectory } from '@/views/ToolDirectory'
import { Notifications } from '@/views/Notifications'

/**
 * 应用目录：实例级的能力与接入面。页内四个 tab（`?tab=` 驱动，与其它合并页
 * 同一套 TabBar）：「MCP」是 scan 节点的服务器注册表，「技能」是实例技能库与
 * 宿主声明的技能，「工具」是宿主命令、工具证据与本机工具文件，「消息」是通知
 * 通道与投递历史。工具调用记录属于项目，留在执行环境的「工具调用」页。
 *
 * 这些配置都在同一节点的所有项目、所有会话间共享，挂在某个项目下等于把同一
 * 份配置复制 N 份；数据仍来自 api.settings、/api/skills 与 /api/notify/*，保存
 * 契约不变。工具目录例外：它按项目读取（/p/<项目>/api/tools），这一页由操作员
 * 选项目。
 */

export type ApplicationsTab = 'mcp' | 'skills' | 'tools' | 'notifications'

export const APPLICATIONS_TABS: readonly TabItem<ApplicationsTab>[] = [
  { id: 'mcp', label: 'MCP' },
  { id: 'skills', label: '技能' },
  { id: 'tools', label: '工具' },
  { id: 'notifications', label: '消息' },
]

/** 行内的接入方式/工具挂载是二选一，用同一个分组样式；两个 Chip 各自暴露
 *  aria-pressed，读屏器不需要靠颜色判断当前值。 */
function ChoiceRow({
  label,
  options,
  onPick,
}: {
  label: string
  options: { id: string; label: string; active: boolean }[]
  onPick: (id: string) => void
}) {
  return (
    <div>
      <span className="mb-1.5 block text-caption font-medium leading-4 text-ink-2">{label}</span>
      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={label}>
        {options.map((option) => (
          <Chip key={option.id} active={option.active} onClick={() => onPick(option.id)}>{option.label}</Chip>
        ))}
      </div>
    </div>
  )
}

function ServerForm({
  row,
  index,
  problem,
  onChange,
  onRemove,
}: {
  row: McpFormRow
  index: number
  problem?: McpFormProblem
  onChange: (patch: Partial<McpFormRow>) => void
  onRemove: () => void
}) {
  const prefix = `服务器 ${index + 1}`
  // 错误落在出错的那个控件上；行内只留一条文字说明，不再重复到页级。
  const invalid = (field: McpFormField) => (problem?.field === field ? true : undefined)
  return (
    <div className="zrcin-inset space-y-3 rounded-lg p-3">
      <div className="flex items-center gap-2">
        <span className="text-caption font-medium text-ink-2">{prefix}</span>
        <span className="zrcin-mono min-w-0 truncate text-meta text-ink-3">{row.alias.trim() || '未命名'}</span>
        <Button
          size="xs"
          variant="ghost"
          className="ml-auto shrink-0"
          aria-label={`移除${prefix}`}
          title="移除这个服务器"
          onClick={onRemove}
        >
          <Trash2 className="h-3.5 w-3.5" />
        </Button>
      </div>

      <div className="grid gap-3 md:grid-cols-2">
        <Field label="别名" hint="字母、数字、- 和 _">
          <Input
            aria-label={`${prefix}别名`}
            value={row.alias}
            data-user-invalid={invalid('alias')}
            aria-invalid={invalid('alias')}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => onChange({ alias: e.target.value })}
            placeholder="playwright"
          />
        </Field>
        <ChoiceRow
          label="接入方式"
          options={[
            { id: 'command', label: '本地命令', active: row.mode === 'command' },
            { id: 'url', label: '远程 URL', active: row.mode === 'url' },
          ]}
          onPick={(id) => onChange({ mode: id === 'url' ? 'url' : 'command' })}
        />
      </div>

      {row.mode === 'command' ? (
        <div className="grid gap-3 md:grid-cols-2">
          <Field label="命令" hint="可执行文件或绝对路径">
            <Input
              aria-label={`${prefix}命令`}
              className="font-mono text-caption"
              value={row.command}
              data-user-invalid={invalid('command')}
              aria-invalid={invalid('command')}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ command: e.target.value })}
              placeholder="npx"
            />
          </Field>
          <Field label="工作目录" hint="留空继承 scan 节点的进程目录">
            <Input
              aria-label={`${prefix}工作目录`}
              className="font-mono text-caption"
              value={row.cwd}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ cwd: e.target.value })}
              placeholder="/opt/tools"
            />
          </Field>
          <Field label="参数" hint="每行一个参数">
            <Textarea
              aria-label={`${prefix}参数`}
              rows={3}
              className="font-mono text-caption"
              value={row.args}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ args: e.target.value })}
              placeholder={'-y\n@playwright/mcp'}
            />
          </Field>
          <Field label="环境变量" hint="每行一条，KEY=VALUE">
            <Textarea
              aria-label={`${prefix}环境变量`}
              rows={3}
              className="font-mono text-caption"
              value={row.env}
              data-user-invalid={invalid('env')}
              aria-invalid={invalid('env')}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ env: e.target.value })}
              placeholder="API_KEY=***"
            />
          </Field>
        </div>
      ) : (
        <div className="grid gap-3 md:grid-cols-2">
          <Field label="服务地址" hint="HTTP(S) 绝对地址；认证信息放请求头">
            <Input
              aria-label={`${prefix}服务地址`}
              className="font-mono text-caption"
              value={row.url}
              data-user-invalid={invalid('url')}
              aria-invalid={invalid('url')}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ url: e.target.value })}
              placeholder="https://mcp.example/sse"
            />
          </Field>
          <Field label="请求头" hint="每行一条，Name=Value">
            <Textarea
              aria-label={`${prefix}请求头`}
              rows={3}
              className="font-mono text-caption"
              value={row.headers}
              data-user-invalid={invalid('headers')}
              aria-invalid={invalid('headers')}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ headers: e.target.value })}
              placeholder="Authorization=Bearer ***"
            />
          </Field>
        </div>
      )}

      <div className="grid gap-3 md:grid-cols-2">
        <ChoiceRow
          label="工具挂载"
          options={[
            { id: 'all', label: '全部工具', active: row.toolsMode === 'all' },
            { id: 'only', label: '指定工具', active: row.toolsMode === 'only' },
          ]}
          onPick={(id) => onChange({ toolsMode: id === 'only' ? 'only' : 'all' })}
        />
        {row.toolsMode === 'only' ? (
          <Field label="工具白名单" hint="每行一个工具名；留空表示一个也不挂载">
            <Textarea
              aria-label={`${prefix}工具白名单`}
              rows={2}
              className="font-mono text-caption"
              value={row.tools}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange({ tools: e.target.value })}
              placeholder="browser_navigate"
            />
          </Field>
        ) : (
          <div className="hidden md:block" aria-hidden="true" />
        )}
      </div>

      <div className="grid gap-3 md:grid-cols-2">
        <Field label="启动超时" hint="秒；留空用宿主默认">
          <Input
            aria-label={`${prefix}启动超时`}
            inputMode="numeric"
            value={row.startupTimeout}
            data-user-invalid={invalid('startupTimeout')}
            aria-invalid={invalid('startupTimeout')}
            onChange={(e) => onChange({ startupTimeout: e.target.value })}
            placeholder="30"
          />
        </Field>
        <Field label="调用超时" hint="秒；留空用宿主默认">
          <Input
            aria-label={`${prefix}调用超时`}
            inputMode="numeric"
            value={row.timeout}
            data-user-invalid={invalid('timeout')}
            aria-invalid={invalid('timeout')}
            onChange={(e) => onChange({ timeout: e.target.value })}
            placeholder="120"
          />
        </Field>
      </div>

      {problem && (
        <span role="alert" className="flex items-start gap-1 text-meta leading-4 text-destructive">
          <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
          <span className="zrcin-break">{problem.message}</span>
        </span>
      )}
    </div>
  )
}

/**
 * MCP 服务器注册表：表单编辑 + 分享片段。数据与保存契约沿用 settings 的
 * mcp_servers（PUT 应用整份视图，所以模型半区随行）；已保存密钥读回是 ***，
 * 原样保存时由服务端与存储值合并。
 */
export function McpServersPanel({ settings }: { settings: AsyncState<SettingsView> }) {
  const data = settings.data
  const [rows, setRows] = useState<McpFormRow[]>(() => mcpFormRows(data?.mcp_servers))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [problem, setProblem] = useState<McpFormProblem | null>(null)
  const [warnings, setWarnings] = useState<string[]>([])
  const [apply, setApply] = useState<{ tone: 'success' | 'warning' | 'info'; text: string } | null>(null)
  // 未保存的编辑不能被一次后台刷新冲掉；用 ref 让同步 effect 读到的总是最新值。
  const touched = useRef(false)
  const nextKey = useRef(1)
  const copy = useCopyFeedback()

  const count = Object.keys(data?.mcp_servers ?? {}).length
  const loadError = settings.error
  const built = useMemo(() => buildMcpServers(rows), [rows])
  const saved = useMemo(() => buildMcpServers(mcpFormRows(data?.mcp_servers)), [data?.mcp_servers])
  // 两边的 tools 都经同一条 parse 归一，比较的是真正会提交的形状。
  const dirty = !!data && (built.value == null || JSON.stringify(built.value) !== JSON.stringify(saved.value))
  const share = built.value ? mcpShareJSON(built.value) : ''

  const signature = JSON.stringify(data?.mcp_servers ?? null)
  useEffect(() => {
    // 服务端快照变了（首次到达或点了刷新）且本地没有未保存编辑时，采纳新值。
    if (touched.current) return
    setRows(mcpFormRows(data?.mcp_servers))
    // data 的签名覆盖了 mcp_servers 的每次变化；data 本身不是稳定引用。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature])

  function update(key: string, patch: Partial<McpFormRow>) {
    setRows((current) => current.map((row) => (row.key === key ? { ...row, ...patch } : row)))
    touched.current = true
    setError('')
    setProblem(null)
    setApply(null)
  }

  function addServer() {
    const key = `new-${nextKey.current++}`
    setRows((current) => [...current, blankMcpRow(key)])
    touched.current = true
    setApply(null)
  }

  function removeServer(key: string) {
    setRows((current) => current.filter((row) => row.key !== key))
    touched.current = true
    setError('')
    setProblem((current) => (current?.rowKey === key ? null : current))
    setApply(null)
  }

  async function save() {
    if (!data) return
    const result = buildMcpServers(rows)
    setWarnings(result.warnings)
    if (!result.value) {
      setProblem(result.problem ?? null)
      setError(result.problem ? '' : result.error ?? 'MCP 服务器配置无效')
      setApply(null)
      return
    }
    setBusy(true)
    setError('')
    setProblem(null)
    setApply(null)
    try {
      const body: Partial<SettingsView> = { ...settingsModelPayload(data), mcp_servers: result.value }
      const next = await api.saveSettings(body)
      settings.setData(next)
      touched.current = false
      setRows(mcpFormRows(next.mcp_servers))
      setApply(settingsApplyNotice(next))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel
      title="MCP 服务器配置"
      extra={loadError
        ? <Badge size="sm" variant="danger">读取失败</Badge>
        : <Badge size="sm" variant={count > 0 ? 'success' : 'muted'}>{count > 0 ? `已配置 ${count} 个` : 'MCP 未启用'}</Badge>}
      bodyClassName="space-y-3"
    >
      <p className="text-caption leading-relaxed text-ink-2">
        同一 scan 节点上的 commander 与 executor 共享这些服务器；节点启动时读取配置，保存后按回执决定是否重启。
      </p>

      {loadError && (
        <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <span className="min-w-0 zrcin-break">当前配置读取失败：{loadError}</span>
            <Button size="xs" variant="outline" onClick={() => settings.reload()} disabled={settings.loading || settings.refreshing}>
              {settings.refreshing ? '重试中…' : '重试'}
            </Button>
          </div>
        </Callout>
      )}

      {!data && settings.loading ? (
        <p className="text-caption text-ink-3">正在读取 MCP 配置…</p>
      ) : (
        <>
          {rows.length === 0 ? (
            <p className="text-caption leading-relaxed text-ink-3">
              还没有服务器。添加一个后填写命令或服务地址；留空保存会清空注册表。
            </p>
          ) : (
            <div className="space-y-3">
              {rows.map((row, index) => (
                <ServerForm
                  key={row.key}
                  row={row}
                  index={index}
                  problem={problem?.rowKey === row.key ? problem : undefined}
                  onChange={(patch) => update(row.key, patch)}
                  onRemove={() => removeServer(row.key)}
                />
              ))}
            </div>
          )}

          <div>
            <Button size="sm" variant="outline" onClick={addServer}>
              <Plus className="h-3.5 w-3.5" /> 添加服务器
            </Button>
          </div>

          {error && (
            <span role="alert" className="flex items-start gap-1 text-meta leading-4 text-destructive">
              <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
              <span className="zrcin-break">{error}</span>
            </span>
          )}
          {warnings.length > 0 && (
            <Callout tone="warning">
              <ul role="list" className="space-y-0.5">{warnings.map((w) => <li key={w} className="zrcin-break">{w}</li>)}</ul>
            </Callout>
          )}

          <div aria-live="polite" className="space-y-2">
            {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => void save()} disabled={!dirty || busy} loading={busy} loadingLabel="保存中…">保存 MCP 配置</Button>
            <Button variant="outline" onClick={() => settings.reload()} disabled={busy || settings.refreshing}>刷新配置</Button>
          </div>

          <div className="space-y-3 border-t border-hairline pt-3">
            <div className="flex items-center gap-2">
              <h3 className="text-caption font-medium text-ink">分享配置</h3>
              <Badge size="sm" variant="muted">JSON</Badge>
            </div>
            <p className="text-caption leading-relaxed text-ink-2">
              按当前表单生成 mcpServers 配置，可粘贴到另一实例的同名表单，或 cyber.yaml 的 mcp 段。
            </p>
            <div className="relative">
              <pre className="zrcin-inset zrcin-mono max-h-64 overflow-auto rounded-lg p-3 pr-20 text-caption leading-relaxed text-ink-2">
                {share || '{}'}
              </pre>
              <Button
                size="xs"
                variant="outline"
                className="absolute right-2 top-2"
                disabled={!share}
                aria-label="复制分享配置"
                title={copy.feedback?.key === 'share' && copy.feedback.status === 'failed' ? '复制失败：请手动选择上面的文本' : '复制分享配置'}
                onClick={() => void copy.copy(share, 'share')}
              >
                {copy.feedback?.key === 'share'
                  ? copy.feedback.status === 'ok'
                    ? <><Check className="h-3.5 w-3.5" /> 已复制</>
                    : <><TriangleAlert className="h-3.5 w-3.5" /> 复制失败</>
                  : <><Copy className="h-3.5 w-3.5" /> 复制</>}
              </Button>
            </div>
            <p className="text-meta leading-4 text-ink-3">
              已保存的密钥读回为 ***；本次新填的值会原样出现在这里。分享前确认接收方与网络范围。
            </p>
          </div>
        </>
      )}
    </Panel>
  )
}

function McpTab() {
  const settings = useLoad<SettingsView>(api.settings)
  return (
    <Page title="应用目录" meta="MCP 服务器注册表 · 同一 scan 节点共享">
      <McpServersPanel settings={settings} />
    </Page>
  )
}

function NotificationsTab() {
  // 通知中心搬进应用目录后仍是同一份实现：只换入口，不复制通道与投递历史。
  return <Notifications />
}

export function Applications({ tab, onTab }: { tab: ApplicationsTab; onTab: (tab: ApplicationsTab) => void }) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={APPLICATIONS_TABS} tab={tab} onTab={onTab} ariaLabel="应用目录" panelId="apps-panel" />}>
      <div id="apps-panel" role="tabpanel" aria-labelledby={`apps-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'mcp'
          ? <McpTab />
          : tab === 'skills'
            ? <Skills />
            : tab === 'notifications'
              ? <NotificationsTab />
              : <ToolDirectory />}
      </div>
    </PageTabsContext.Provider>
  )
}
