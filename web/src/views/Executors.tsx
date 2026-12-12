import { Suspense, lazy, useState, type ReactNode } from 'react'
import {
  Check,
  Copy,
  Cpu,
  FileSearch,
  Network,
  Play,
  Plus,
  RefreshCw,
  Server,
  SquareTerminal,
  Trash2,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  SkeletonCard,
  SkeletonList,
  StatusIndicator,
  useConfirm,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, Panel } from '@/components/Page'
import { AddExecutorDialog } from '@/components/AddExecutorDialog'
import { ResourceGauge } from '@/components/ResourceGauge'
import { HubCard } from './HubCard'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { formatBytesPair, usagePercent } from '@/lib/resource-gauge'
import { hostPresentation } from '@/lib/nodes'
import type { ExecutorSpec, ExecutorStatus, NodeInfo } from '@/lib/types'

// The terminal chunk is only downloaded when a shell is opened: visiting the
// fleet must not pull xterm.
const NodeTerminal = lazy(() =>
  import('@/components/NodeTerminal').then((m) => ({ default: m.NodeTerminal })),
)

/**
 * 执行器页：执行环境里唯一的机器列表。本机、已登记待部署/在线的远程机器、
 * 以及手工接入但未登记的执行器（cyber-audit、直接 join 的 scan）都在这里，
 * 一台机器只出现一次。登记/部署与项目绑定是同一实体的两个面，因此放在同一
 * 张卡上：绑定走 nodes 接口，部署与移除走执行器接口。
 *
 * 版面：两列等高卡片（窄容器单列），每张卡固定四段——状态、关键信息、资源
 * 占用、操作。资源读数只有本机实测；远端执行器不向控制面上报用量，用「—」
 * 加原因呈现，不画 0% 也不留空。
 */

type Tone = 'success' | 'warning' | 'muted' | 'destructive'

const STATUS_META: Record<ExecutorStatus, { label: string; tone: Tone }> = {
  pending: { label: '待部署', tone: 'muted' },
  deployed: { label: '已部署', tone: 'warning' },
  online: { label: '在线', tone: 'success' },
  failed: { label: '失败', tone: 'destructive' },
}

const OS_LABEL: Record<string, string> = { linux: 'Linux', windows: 'Windows', macos: 'macOS' }

/** 地址按主机:端口展示：去掉 scheme，保留端口，路径与凭据不进列表。 */
function endpointHost(endpoint?: string): string {
  if (!endpoint) return ''
  try {
    const url = new URL(endpoint)
    return url.port ? `${url.hostname}:${url.port}` : url.hostname
  } catch {
    return endpoint.replace(/^[a-z]+:\/\//i, '')
  }
}

function Fact({ label, value, mono }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="flex min-w-0 items-baseline justify-between gap-2">
      <dt className="shrink-0 text-ink-3">{label}</dt>
      <dd
        className={cn('min-w-0 truncate text-right text-ink-2', mono && 'font-mono text-meta')}
        title={typeof value === 'string' ? value : undefined}
      >
        {value}
      </dd>
    </div>
  )
}

/** Project binding actions shared by executor cards and bare nodes. */
function BindingActions({
  node,
  nodeCount,
  saving,
  onBind,
}: {
  node: NodeInfo
  nodeCount: number
  saving: boolean
  onBind: (id: string, enable: boolean, makeDefault?: boolean) => void
}) {
  if (node.bound && nodeCount === 1) {
    return <span className="text-caption text-ink-3">唯一执行器</span>
  }
  return (
    <>
      <Button
        size="xs"
        variant={node.bound ? 'soft' : 'outline'}
        disabled={saving}
        onClick={() => onBind(node.id, !node.bound)}
      >
        {node.bound ? '移出项目' : '启用到项目'}
      </Button>
      {node.bound && !node.project_default && (
        <Button size="xs" variant="ghost" disabled={saving} onClick={() => onBind(node.id, true, true)}>
          设为默认
        </Button>
      )}
      {node.project_default && <Badge size="sm" variant="primary">项目默认</Badge>}
    </>
  )
}

function HostStatusLine({ node }: { node: NodeInfo }) {
  const runtime = hostPresentation(
    node.host ?? (node.online !== undefined
      ? {
          online: node.online,
          ready: !!node.ready,
          last_error: node.config_error,
          pid: 0,
          restarts: 0,
          endpoint: node.endpoint ?? '',
          failed_ready: 0,
          unhealthy: false,
        }
      : undefined),
  )
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-meta leading-4 text-ink-3">
      <StatusIndicator compact status={runtime.status} label={runtime.label} />
      {node.host && node.host.pid > 0 && <span className="zrcin-nums font-mono">PID {node.host.pid}</span>}
      {node.host && <span>重启 <span className="zrcin-nums font-mono">{node.host.restarts}</span> 次</span>}
    </div>
  )
}

function NodeNote({ node }: { node: NodeInfo }) {
  return (
    <>
      {node.note && <p className="zrcin-break mt-2 text-caption leading-relaxed text-ink-2">{node.note}</p>}
      {node.host && !node.host.ready && (
        <Callout tone="destructive" className="mt-2">
          <div className="zrcin-break whitespace-pre-wrap text-caption">
            {node.host.last_error || '宿主正在启动，等待模型就绪。'}
          </div>
          <div className="mt-1 text-caption">
            默认模型暂不能派发。检查模型账户、连接与配置后，
            <a href="/g/?view=settings" className="underline underline-offset-2">到设置 → 模型保存重试</a>；无需绑定执行器。
          </div>
        </Callout>
      )}
    </>
  )
}

const METRICS = ['CPU', '内存', '磁盘'] as const

/**
 * 资源占用：本机读实测三表盘；远端没有上报通道时三只虚线表盘写「—」并在下方说明。
 * 两种形态占同一位置，两列卡片的高度与段落顺序因此保持一致。
 */
function ResourceMeters({ spec, node }: { spec?: ExecutorSpec; node?: NodeInfo }) {
  const r = spec?.resources
  const local = Boolean(spec?.local)
  return (
    <div className="mt-3">
      <div className="mb-2 flex items-center justify-between text-meta text-ink-3">
        <span>资源占用</span>
        {local && <span>每 5 秒刷新</span>}
      </div>
      {r?.available ? (
        <div className="grid grid-cols-3 gap-2">
          <ResourceGauge label="CPU" percent={r.cpu_percent} detail={`负载 ${r.load1.toFixed(1)}`} />
          <ResourceGauge label="内存" percent={usagePercent(r.mem_used, r.mem_total)} detail={formatBytesPair(r.mem_used, r.mem_total)} />
          <ResourceGauge label="磁盘" percent={usagePercent(r.disk_used, r.disk_total)} detail={formatBytesPair(r.disk_used, r.disk_total)} />
        </div>
      ) : (
        <>
          <div className="grid grid-cols-3 gap-2">
            {METRICS.map((label) => (
              <ResourceGauge key={label} label={label} percent={null} />
            ))}
          </div>
          <p className="mt-2 text-meta leading-4 text-ink-3">
            {r ? r.reason || '资源状态不可用' : node?.transport === 'audit'
              ? '一次性进程不常驻，不上报资源用量。'
              : '远端执行器还不向控制面上报资源用量。'}
          </p>
        </>
      )}
    </div>
  )
}

function ExecutorCard({
  spec,
  node,
  nodeCount,
  saving,
  onBind,
  onTerminal,
  onDeployed,
  onDeleted,
}: {
  spec: ExecutorSpec
  node?: NodeInfo
  nodeCount: number
  saving: boolean
  onBind: (id: string, enable: boolean, makeDefault?: boolean) => void
  onTerminal: (id: string) => void
  onDeployed: (spec: ExecutorSpec, command: string) => void
  onDeleted: (id: string) => void
}) {
  const confirm = useConfirm()
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const [command, setCommand] = useState('')
  const [copied, setCopied] = useState(false)

  const address = spec.access === 'ssh'
    ? `${spec.username}@${spec.host}${spec.port ? `:${spec.port}` : ''}`
    : endpointHost(node?.endpoint) || '等待接入'

  async function deploy() {
    setBusy(true); setError(''); setNote('')
    try {
      const res = await api.deployExecutor(spec.id)
      setCommand(res.command)
      const route = res.tunnel === 'relay'
        ? '执行器经 4zrouter 中继连回 Hub。'
        : '未配置中继：Hub 地址是本机环回，远端目标连不回来。'
      setNote((res.mode === 'ssh' ? 'SSH 部署已完成。' : '复制下面的命令到目标机执行。') + route)
      onDeployed(spec, res.command)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    const ok = await confirm({
      title: '移除执行器',
      description: `移除 ${spec.name || spec.id} 的登记与封存凭据。已部署的机器不会自动卸载。`,
      confirmLabel: '移除',
      destructive: true,
    })
    if (!ok) return
    setBusy(true); setError('')
    try {
      await api.deleteExecutor(spec.id)
      onDeleted(spec.id)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function copy() {
    try { await navigator.clipboard.writeText(command); setCopied(true); setTimeout(() => setCopied(false), 1500) } catch { /* ignore */ }
  }

  return (
    <div className="zrcin-panel flex h-full min-w-0 flex-col rounded-xl p-4">
      <div className="flex items-start gap-2.5">
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-hairline bg-surface-2"><Cpu className="h-4 w-4 text-ink-2" /></span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="truncate text-ui font-medium text-ink">{spec.name || spec.id}</h3>
            <Badge size="sm" variant={STATUS_META[spec.status]?.tone ?? 'muted'}>{STATUS_META[spec.status]?.label ?? spec.status}</Badge>
            {node?.bound && <Badge size="sm" variant="secondary">已启用</Badge>}
          </div>
          <p className="zrcin-break mt-0.5 truncate font-mono text-meta text-ink-3">{spec.id}</p>
        </div>
      </div>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-caption">
        <Fact label="系统" value={`${OS_LABEL[spec.os] ?? spec.os} · ${spec.arch}`} />
        <Fact label="接入" value={spec.access === 'ssh' ? 'SSH' : '命令'} />
        <Fact label="地址" value={address} mono />
        <Fact label="运行" value={spec.run_mode === 'background' ? '后台' : '前台'} />
      </dl>

      {node ? (
        <>
          <HostStatusLine node={node} />
          <NodeNote node={node} />
          {node.terminal && (
            <div className="mt-2.5 flex flex-wrap items-center gap-2">
              <Button size="xs" variant="ghost" onClick={() => onTerminal(node.id)}>
                <SquareTerminal className="h-3.5 w-3.5" /> 终端
              </Button>
            </div>
          )}
        </>
      ) : (
        <p className="mt-2 text-caption text-ink-3">
          {spec.status === 'pending' ? '尚未部署：生成命令或 SSH 部署后，接入 Hub 即可启用。' : '执行器尚未连回 Hub。'}
        </p>
      )}

      <ResourceMeters spec={spec} node={node} />

      {(note || error) && (
        <div className="mt-3">
          {error ? <Callout tone="destructive">{error}</Callout> : <span className="text-caption text-ink-2">{note}</span>}
        </div>
      )}

      {command && (
        <div className="mt-3">
          <div className="flex items-center justify-between">
            <span className="text-meta text-ink-3">接入命令</span>
            <Button type="button" size="xs" variant="ghost" onClick={() => void copy()}>
              {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />} {copied ? '已复制' : '复制'}
            </Button>
          </div>
          <pre className="zrcin-scroll zrcin-break mt-1 max-h-32 overflow-auto rounded-lg border border-hairline bg-background p-2.5 font-mono text-meta leading-relaxed text-ink-2">{command}</pre>
        </div>
      )}

      <div className="mt-auto flex flex-wrap items-center gap-2 border-t border-hairline pt-3">
        {node && <BindingActions node={node} nodeCount={nodeCount} saving={saving} onBind={onBind} />}
        <div className="ml-auto flex items-center gap-2">
          <Button size="xs" variant="ghost" onClick={() => void remove()} disabled={busy}><Trash2 className="h-3.5 w-3.5" /> 移除</Button>
          <Button size="xs" variant="outline" onClick={() => void deploy()} loading={busy} loadingLabel="部署中…">
            <Play className="h-3.5 w-3.5" /> {spec.access === 'ssh' ? '部署' : '生成命令'}
          </Button>
        </div>
      </div>
    </div>
  )
}

/**
 * 未登记的执行器：手工 join 的 scan、cyber-audit 这类本地一次性进程。它们
 * 没有部署凭据可管，但同样能绑定、设为默认、开终端（AOP 才有 PTY）。
 */
function NodeCard({
  node,
  nodeCount,
  saving,
  onBind,
  onTerminal,
}: {
  node: NodeInfo
  nodeCount: number
  saving: boolean
  onBind: (id: string, enable: boolean, makeDefault?: boolean) => void
  onTerminal: (id: string) => void
}) {
  const audit = node.transport === 'audit'
  return (
    <div className="zrcin-panel flex h-full min-w-0 flex-col rounded-xl p-4">
      <div className="flex items-start gap-2.5">
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-hairline bg-surface-2">
          {audit ? <FileSearch className="h-4 w-4 text-ink-2" /> : <Network className="h-4 w-4 text-ink-2" />}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="truncate text-ui font-medium text-ink">{node.name || node.id}</h3>
            <Badge size="sm" variant={audit ? 'info' : 'muted'}>{audit ? 'cyber-audit' : 'scan'}</Badge>
            {node.bound && <Badge size="sm" variant="secondary">已启用</Badge>}
            {node.shared_case === false && <Badge size="sm" variant="muted">目录不共享</Badge>}
          </div>
          <p className="zrcin-break mt-0.5 truncate font-mono text-meta text-ink-3">{node.id}</p>
        </div>
      </div>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-caption">
        <Fact label="类型" value={audit ? 'cyber-audit' : 'scan'} />
        <Fact label="接入" value={audit ? '本地进程' : 'AOP'} />
        <Fact
          label={audit ? '程序' : '地址'}
          value={(audit ? node.bin : endpointHost(node.endpoint)) || '—'}
          mono
        />
      </dl>

      <HostStatusLine node={node} />
      <NodeNote node={node} />
      <ResourceMeters node={node} />

      <div className="mt-auto flex flex-wrap items-center gap-2 border-t border-hairline pt-3">
        <BindingActions node={node} nodeCount={nodeCount} saving={saving} onBind={onBind} />
        {node.terminal ? (
          <Button size="xs" variant="outline" className="ml-auto" onClick={() => onTerminal(node.id)}>
            <SquareTerminal className="h-3.5 w-3.5" /> 终端
          </Button>
        ) : (
          <span className="ml-auto text-meta text-ink-3">按需启动，无终端</span>
        )}
      </div>
    </div>
  )
}

/**
 * 本机卡：控制面自己也是一台执行器（id=local）。它不是台账记录，所以没有
 * 移除与部署；资源读数随列表每 5 秒刷新，不可用时只说明原因，不画 0%。
 */
function LocalExecutorCard({
  spec,
  node,
  nodeCount,
  saving,
  onBind,
  onTerminal,
}: {
  spec: ExecutorSpec
  node?: NodeInfo
  nodeCount: number
  saving: boolean
  onBind: (id: string, enable: boolean, makeDefault?: boolean) => void
  onTerminal: (id: string) => void
}) {
  const r = spec.resources
  const address = endpointHost(node?.endpoint) || '127.0.0.1'
  return (
    <div className="zrcin-panel flex h-full min-w-0 flex-col rounded-xl p-4">
      <div className="flex items-start gap-2.5">
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-hairline bg-surface-2"><Server className="h-4 w-4 text-ink-2" /></span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="truncate text-ui font-medium text-ink">{spec.name || '本机'}</h3>
            <Badge size="sm" variant="success">在线</Badge>
            {node?.bound && <Badge size="sm" variant="secondary">已启用</Badge>}
          </div>
          <p className="zrcin-break mt-0.5 truncate font-mono text-meta text-ink-3">{spec.id}</p>
        </div>
      </div>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-caption">
        <Fact label="系统" value={`${OS_LABEL[spec.os] ?? spec.os} · ${spec.arch}${r ? ` · ${r.cpus} 核` : ''}`} />
        <Fact label="接入" value="本机控制面" />
        <Fact label="地址" value={address} mono />
      </dl>

      {node && <HostStatusLine node={node} />}
      <ResourceMeters spec={spec} node={node} />

      <div className="mt-auto flex flex-wrap items-center gap-2 border-t border-hairline pt-3">
        {node ? (
          <BindingActions node={node} nodeCount={nodeCount} saving={saving} onBind={onBind} />
        ) : (
          <span className="text-caption text-ink-3">尚未发现本机执行器</span>
        )}
        {node?.terminal && (
          <Button size="xs" variant="outline" className="ml-auto" onClick={() => onTerminal(node.id)}>
            <SquareTerminal className="h-3.5 w-3.5" /> 终端
          </Button>
        )}
      </div>
    </div>
  )
}

type JoinCommand = { args: string[]; note: string; workspace: string; separate: boolean }

export function Executors() {
  const fleet = usePoll(api.executors, 5000)
  const list = usePoll(api.nodes, 4000)
  const executors = fleet.data?.executors ?? []
  const nodes = list.data?.nodes ?? []
  const [adding, setAdding] = useState(false)
  const [joining, setJoining] = useState(false)
  const [join, setJoin] = useState<JoinCommand | null>(null)
  const [terminal, setTerminal] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  const local = executors.find((e) => e.local)
  const localNode = nodes.find((n) => n.local)
  const remote = executors.filter((e) => !e.local)
  const byNode = new Map(nodes.map((n) => [n.id, n]))
  const claimed = new Set<string>()
  for (const spec of remote) {
    if (spec.node_id) claimed.add(spec.node_id)
    claimed.add(spec.id)
  }
  // A node the registry never saw is still a machine: manual scan joins and
  // cyber-audit keep their card instead of disappearing with the old tab.
  const unregistered = nodes.filter((n) => !n.local && !claimed.has(n.id))
  const total = (local ? 1 : 0) + remote.length + unregistered.length

  async function bind(id: string, enable: boolean, makeDefault = false) {
    if (!enable && nodes.length === 1) return
    setSaving(true); setError('')
    const selected = nodes.filter((n) => n.bound).map((n) => n.id)
    const next = enable ? Array.from(new Set([...selected, id])) : selected.filter((n) => n !== id)
    const current = list.data?.project_default ?? ''
    const def = makeDefault ? id : next.includes(current) ? current : next[0] ?? ''
    try {
      await api.setNodes(next, def)
      list.reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  async function setup(shared = true) {
    setError('')
    try {
      setJoin({ ...(await api.nodeJoin(shared)), separate: !shared })
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const loading = fleet.loading && list.loading

  return (
    <Page
      title="执行器"
      scroll={false}
      className="@container"
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => { fleet.reload(); list.reload() }} disabled={fleet.loading || list.loading}>
            <RefreshCw className={cn('h-3.5 w-3.5', (fleet.refreshing || list.refreshing) && 'motion-safe:animate-spin')} /> 刷新
          </Button>
          <Button size="sm" variant="outline" onClick={() => { setJoining((v) => !v); setJoin(null) }}>
            <Plus className="h-3.5 w-3.5" /> 接入新机器
          </Button>
          <Button size="sm" onClick={() => setAdding(true)}><Plus className="h-3.5 w-3.5" /> 添加执行器</Button>
        </>
      }
    >
      <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto overscroll-contain px-3.5 py-4 sm:px-6 @4xl:flex-row @4xl:overflow-hidden">
        <div className="min-w-0 flex-none space-y-4 py-1 pr-1 @4xl:flex-1 @4xl:overflow-y-auto">
          <HubCard />

          {(fleet.error || list.error) && (
            <Callout tone="destructive">
              {fleet.error || list.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => { fleet.reload(); list.reload() }}>重试</Button>
            </Callout>
          )}
          {error && <Callout tone="destructive">{error}</Callout>}
          {list.data?.discovery_error && (
            <Callout tone="warning">执行器发现暂不可用，已保留上次列表：{list.data.discovery_error}</Callout>
          )}

          {joining && (
            <Panel title="接入新机器" extra={<Button size="xs" variant="ghost" onClick={() => { setJoining(false); setJoin(null) }}>收起</Button>}>
              <p className="mb-2 text-caption text-ink-3">
                连接同一个 Hub 后自动发现。共享目录的执行器用同一挂载路径交接文件；不共享目录的执行器由控制面随回合播种输入、回传证据，无需挂载。
              </p>
              <div className="flex gap-2">
                <Button size="sm" variant="outline" onClick={() => void setup()}>共享目录接入</Button>
                <Button size="sm" variant="ghost" onClick={() => void setup(false)}>不共享目录接入</Button>
              </div>
              {join && (
                <div className="mt-3 space-y-2 text-caption">
                  <p>{join.note}</p>
                  {!join.separate && <p className="font-mono zrcin-break">项目目录：{join.workspace}</p>}
                  <pre className="zrcin-break whitespace-pre-wrap rounded bg-surface-2 p-2">
                    cyber-scan {join.args.map((a) => `'${a.replace(/'/g, "'\"'\"'")}'`).join(' ')}
                  </pre>
                  <Button size="xs" variant="ghost" onClick={() => setJoin(null)}>隐藏接入凭据</Button>
                </div>
              )}
            </Panel>
          )}

          {loading && (
            <div className="grid grid-cols-1 gap-4 @3xl:grid-cols-2">
              <SkeletonCard /><SkeletonCard /><SkeletonCard /><SkeletonCard />
            </div>
          )}

          {!loading && (
            <>
              {total > 0 ? (
                <ul role="list" aria-label="执行器" className="grid grid-cols-1 items-stretch gap-4 @3xl:grid-cols-2">
                  {local && (
                    <li className="min-w-0">
                      <LocalExecutorCard
                        spec={local}
                        node={localNode}
                        nodeCount={nodes.length}
                        saving={saving}
                        onBind={bind}
                        onTerminal={setTerminal}
                      />
                    </li>
                  )}
                  {remote.map((spec) => (
                    <li key={spec.id} className="min-w-0">
                      <ExecutorCard
                        spec={spec}
                        node={spec.node_id ? byNode.get(spec.node_id) : undefined}
                        nodeCount={nodes.length}
                        saving={saving}
                        onBind={bind}
                        onTerminal={setTerminal}
                        onDeployed={() => fleet.reload()}
                        onDeleted={() => fleet.reload()}
                      />
                    </li>
                  ))}
                  {unregistered.map((node) => (
                    <li key={node.id} className="min-w-0">
                      <NodeCard
                        node={node}
                        nodeCount={nodes.length}
                        saving={saving}
                        onBind={bind}
                        onTerminal={setTerminal}
                      />
                    </li>
                  ))}
                </ul>
              ) : (
                <Panel bodyClassName="p-8">
                  <EmptyState
                    icon={Cpu}
                    title="还没有执行器"
                    description="添加一台远程机器，SSH 上传 scan 程序并接入 Hub；或在 nodes.json 配置本地 cyber-audit。先在 Hub 配置 4zrouter 中继，远端执行器才能连回来。"
                  />
                </Panel>
              )}
              <p role="status" aria-live="polite" className="sr-only">
                执行器共 {total} 个
              </p>
            </>
          )}

          <Callout tone="info">
            <div className="space-y-1.5 text-caption">
              <p>控制台管理本机 Hub 与配对 scan；连接同一个 Hub 的其他执行器自动出现在列表中，按项目启用并设置默认执行器。</p>
              <p>共享目录的执行器之间通过项目目录交接文件，绝对路径必须一致；声明目录不共享的执行器由控制面随回合播种输入并回传证据。远端执行器还需能访问平台 API；断线时会话保留在原执行器，不自动改派。</p>
              <p>终端连接所选 scan；关闭面板不会停止执行器。其他 scan 的进程由其启动方管理。</p>
            </div>
          </Callout>
        </div>

        {terminal && (
          <div className="flex h-[420px] min-w-0 flex-none flex-col gap-2 pb-1 @4xl:h-auto @4xl:flex-[1.15]">
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl">
              <Suspense
                fallback={
                  <div className="zrcin-panel flex h-full min-h-[200px] flex-col gap-3 rounded-xl p-4">
                    <span className="text-caption text-ink-2">终端内核加载中…</span>
                    <SkeletonList count={4} />
                  </div>
                }
              >
                <NodeTerminal node={terminal} onClose={() => setTerminal(null)} />
              </Suspense>
            </div>
            <p className="zrcin-break px-1 font-mono text-meta leading-4 text-ink-3">
              终端运行在所选 scan 执行器；关闭面板不会停止执行器。
            </p>
          </div>
        )}
      </div>

      <AddExecutorDialog open={adding} onOpenChange={setAdding} onCreated={() => fleet.reload()} />
    </Page>
  )
}
