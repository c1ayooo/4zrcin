import { Suspense, lazy, useState, type ReactNode } from 'react'
import {
  Check,
  Copy,
  Cpu,
  FileSearch,
  Network,
  Plus,
  RefreshCw,
  Server,
  SquareTerminal,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  SkeletonCard,
  SkeletonList,
  StatusIndicator,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, Panel } from '@/components/Page'
import { HubCard } from './HubCard'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { hostPresentation } from '@/lib/nodes'
import type { NodeInfo } from '@/lib/types'

// The terminal chunk is only downloaded when a shell is opened: visiting the
// fleet must not pull xterm.
const NodeTerminal = lazy(() =>
  import('@/components/NodeTerminal').then((m) => ({ default: m.NodeTerminal })),
)

/**
 * 执行器页：执行环境里唯一的机器列表。本机、手工接入的 scan 与本地
 * cyber-audit 都在这里，一台机器只出现一次；绑定与设默认走 nodes 接口。
 *
 * 版面：两列等高卡片（窄容器单列），每张卡固定四段——状态、关键信息、
 * 宿主运行态、操作。一次性进程不常驻，没有资源读数可画，卡片只报状态。
 */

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

/** Project binding actions shared by every machine card. */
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

/** 本机、AOP scan 与本地 cyber-audit 共用一张卡：徽标与关键信息按类型取。 */
function MachineCard({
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
  const local = Boolean(node.local)
  const audit = node.transport === 'audit'
  const kindLabel = local ? '本机' : audit ? 'cyber-audit' : 'scan'
  const icon = local ? <Server className="h-4 w-4 text-ink-2" /> : audit ? <FileSearch className="h-4 w-4 text-ink-2" /> : <Network className="h-4 w-4 text-ink-2" />
  return (
    <div className="zrcin-panel flex h-full min-w-0 flex-col rounded-xl p-4">
      <div className="flex items-start gap-2.5">
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-hairline bg-surface-2">{icon}</span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="truncate text-ui font-medium text-ink">{local ? '本机' : node.name || node.id}</h3>
            <Badge size="sm" variant={local ? 'success' : audit ? 'info' : 'muted'}>{kindLabel}</Badge>
            {node.bound && <Badge size="sm" variant="secondary">已启用</Badge>}
          </div>
          <p className="zrcin-break mt-0.5 truncate font-mono text-meta text-ink-3">{node.id}</p>
        </div>
      </div>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-caption">
        <Fact label="类型" value={kindLabel} />
        <Fact label="接入" value={local ? '本机控制面' : audit ? '本地进程' : 'AOP'} />
        <Fact
          label={local ? '地址' : audit ? '程序' : '地址'}
          value={(local ? endpointHost(node.endpoint) : audit ? node.bin : endpointHost(node.endpoint)) || '—'}
          mono
        />
      </dl>

      <HostStatusLine node={node} />
      <NodeNote node={node} />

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

type JoinCommand = { args: string[]; note: string; workspace: string; api_url?: string }

export function Executors() {
  const list = usePoll(api.nodes, 4000)
  const nodes = list.data?.nodes ?? []
  const [joining, setJoining] = useState(false)
  const [join, setJoin] = useState<JoinCommand | null>(null)
  const [terminal, setTerminal] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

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

  async function setup() {
    setError('')
    try {
      setJoin(await api.nodeJoin())
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const loading = list.loading

  return (
    <Page
      title="执行器"
      scroll={false}
      className="@container"
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => list.reload()} disabled={list.loading}>
            <RefreshCw className={cn('h-3.5 w-3.5', list.refreshing && 'motion-safe:animate-spin')} /> 刷新
          </Button>
          <Button size="sm" variant="outline" onClick={() => { setJoining((v) => !v); setJoin(null) }}>
            <Plus className="h-3.5 w-3.5" /> 接入新机器
          </Button>
        </>
      }
    >
      <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto overscroll-contain px-3.5 py-4 sm:px-6 @4xl:flex-row @4xl:overflow-hidden">
        <div className="min-w-0 flex-none space-y-4 py-1 pr-1 @4xl:flex-1 @4xl:overflow-y-auto">
          <HubCard />

          {list.error && (
            <Callout tone="destructive">
              {list.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => list.reload()}>重试</Button>
            </Callout>
          )}
          {error && <Callout tone="destructive">{error}</Callout>}
          {list.data?.discovery_error && (
            <Callout tone="warning">执行器发现暂不可用，已保留上次列表：{list.data.discovery_error}</Callout>
          )}

          {joining && (
            <Panel title="接入新机器" extra={<Button size="xs" variant="ghost" onClick={() => { setJoining(false); setJoin(null) }}>收起</Button>}>
              <p className="mb-2 text-caption text-ink-3">
                连接同一个 Hub 后自动发现。执行器用同一挂载路径交接文件，项目目录必须一致。
              </p>
              <div className="flex gap-2">
                <Button size="sm" variant="outline" onClick={() => void setup()}>获取接入命令</Button>
              </div>
              {join && (
                <div className="mt-3 space-y-2 text-caption">
                  <p>{join.note}</p>
                  <p className="font-mono zrcin-break">项目目录：{join.workspace}</p>
                  {join.api_url && <p className="font-mono zrcin-break">控制台：{join.api_url}</p>}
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
              {nodes.length > 0 ? (
                <ul role="list" aria-label="执行器" className="grid grid-cols-1 items-stretch gap-4 @3xl:grid-cols-2">
                  {nodes.map((node) => (
                    <li key={node.id} className="min-w-0">
                      <MachineCard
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
                    description="接入一台机器：本机宿主启动后自动出现在这里，或在 nodes.json 配置本地 cyber-audit。"
                  />
                </Panel>
              )}
              <p role="status" aria-live="polite" className="sr-only">
                执行器共 {nodes.length} 个
              </p>
            </>
          )}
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
    </Page>
  )
}
