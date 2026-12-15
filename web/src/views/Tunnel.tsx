import { AlertTriangle, Waypoints } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { usePoll, type AsyncState } from '@/lib/hooks'
import type { PierForwardView, PierNodeView, PierRelayView } from '@/lib/types'

/**
 * 隧道是实例级的：控制面经 pier 的隧道引擎把 Hub 与控制台两个端口反向发布到
 * 一台中继，已部署节点全部主动出连。本页只读，展示这份代理关系与每个端口的
 * 可达状态；数据来自 /api/pier/tunnel（部署记录 + 运行中的发布）与
 * /api/pier/nodes（节点心跳）。
 */

const ONLINE = 'var(--signal-live)'
const OFFLINE = 'var(--signal-attention)'
const IDLE = 'var(--ink-3)'
const LINE = 'var(--hairline)'
const TEXT = 'var(--ink-2)'
const HINT = 'var(--ink-3)'

function reachableColor(reachable: boolean | null): string {
  return reachable === true ? ONLINE : reachable === false ? OFFLINE : IDLE
}

/** 控制面 → 引擎 → 中继 → 发布端口 → 节点 的固定拓扑。层级与坐标是设计出来的，
 *  不做力导向：这条链路是确定的，读者要的是认出它，不是探索它。 */
function Topology({ relay, forwards, nodes, alive }: {
  relay: PierRelayView
  forwards: PierForwardView[]
  nodes: PierNodeView[]
  alive: boolean
}) {
  const hub = forwards.find(f => f.publish_port === relay.hub_port)
  const web = forwards.find(f => f.publish_port === relay.console_port)
  const chain = alive ? ONLINE : OFFLINE
  const shown = nodes.slice(0, 3)
  const rest = nodes.length - shown.length
  return (
    <svg viewBox="0 0 920 250" className="w-full" role="img" aria-label={`控制面经中继 ${relay.addr} 发布 Hub 与控制台，${nodes.length} 个已部署节点出连`}>
      {/* 控制面 → 引擎 → 中继 */}
      <line x1="86" y1="125" x2="228" y2="125" stroke={chain} strokeWidth="1.5" />
      <line x1="272" y1="125" x2="424" y2="125" stroke={chain} strokeWidth="1.5" />
      {/* 中继 → 两个发布端口 */}
      <line x1="476" y1="125" x2="560" y2="70" stroke={LINE} strokeWidth="1.5" />
      <line x1="476" y1="125" x2="560" y2="180" stroke={LINE} strokeWidth="1.5" />
      {/* 发布端口转发回本机服务 */}
      {hub && <line x1="545" y1="70" x2="86" y2="100" stroke={LINE} strokeWidth="1" strokeDasharray="4 4" />}
      {web && <line x1="545" y1="180" x2="86" y2="150" stroke={LINE} strokeWidth="1" strokeDasharray="4 4" />}
      {/* 节点 → 中继 */}
      {shown.map((node, i) => {
        const y = [55, 125, 195][i] ?? 125
        return <line key={node.id} x1="834" y1={y} x2="478" y2="125" stroke={LINE} strokeWidth="1.5" />
      })}

      {/* 控制面 */}
      <circle cx="60" cy="125" r="26" fill="none" stroke={TEXT} strokeWidth="1.5" />
      <text x="60" y="121" textAnchor="middle" fontSize="12" fill={TEXT}>控制面</text>
      <text x="60" y="136" textAnchor="middle" fontSize="12" fill={HINT}>本机</text>

      {/* 引擎 */}
      <circle cx="250" cy="125" r="22" fill="none" stroke={chain} strokeWidth="1.5" />
      <text x="250" y="121" textAnchor="middle" fontSize="12" fill={TEXT}>引擎</text>
      <text x="250" y="136" textAnchor="middle" fontSize="12" fill={HINT}>4zrouter</text>

      {/* 中继 */}
      <circle cx="450" cy="125" r="26" fill="none" stroke={TEXT} strokeWidth="1.5" />
      <text x="450" y="121" textAnchor="middle" fontSize="12" fill={TEXT}>中继</text>
      <text x="450" y="136" textAnchor="middle" fontSize="12" className="zrcin-nums" fill={HINT}>{relay.addr}</text>

      {/* 发布端口 */}
      {[{ f: hub, y: 70, label: 'Hub' }, { f: web, y: 180, label: '控制台' }].map(({ f, y, label }) => (
        <g key={label}>
          <rect x="560" y={y - 17} width="150" height="34" rx="8" fill="none" stroke={f ? reachableColor(f.reachable) : IDLE} strokeWidth="1.5" />
          <text x="568" y={y - 3} fontSize="12" fill={TEXT}>{label}</text>
          {f && <text x="568" y={y + 11} fontSize="12" className="zrcin-nums" fill={HINT}>{`:${f.publish_port} → ${f.local}`}</text>}
          {!f && <text x="568" y={y + 11} fontSize="12" fill={HINT}>未发布</text>}
        </g>
      ))}

      {/* 已部署节点 */}
      {shown.map((node, i) => {
        const y = [55, 125, 195][i] ?? 125
        const color = node.online ? ONLINE : OFFLINE
        return (
          <g key={node.id}>
            <circle cx="860" cy={y} r="20" fill="none" stroke={color} strokeWidth="1.5" />
            <text x="860" y={y - 24} textAnchor="middle" fontSize="12" fill={TEXT}>{node.name}</text>
            <text x="860" y={y + 4} textAnchor="middle" fontSize="12" fill={color}>{node.online ? '在线' : '离线'}</text>
          </g>
        )
      })}
      {rest > 0 && <text x="860" y="235" textAnchor="middle" fontSize="12" fill={HINT}>{`另有 ${rest} 个节点`}</text>}
    </svg>
  )
}

function ForwardRows({ forwards }: { forwards: PierForwardView[] }) {
  return (
    <div className="divide-y divide-hairline">
      {forwards.map(f => (
        <div key={f.publish_port} data-testid={`tunnel-forward-${f.publish_port}`} className="flex flex-wrap items-center gap-2 py-2 first:pt-0 last:pb-0">
          <span className="font-mono text-caption text-ink">{`:${f.publish_port}`}</span>
          <span className="text-caption text-ink-2">{f.local}</span>
          <span className="font-mono text-meta text-ink-3">{f.bind ? `绑定 ${f.bind}` : '绑定所有地址'}</span>
          <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{f.host}</span>
          <Badge size="sm" variant={f.reachable === true ? 'success' : f.reachable === false ? 'destructive' : 'muted'}>
            {f.reachable === true ? '已发布' : f.reachable === false ? '不可达' : '无法从本机探测'}
          </Badge>
        </div>
      ))}
    </div>
  )
}

function NodeRows({ nodes }: { nodes: PierNodeView[] }) {
  return (
    <div className="divide-y divide-hairline">
      {nodes.map(node => (
        <div key={node.id} data-testid={`tunnel-node-${node.id}`} className="py-2 first:pt-0 last:pb-0">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-caption text-ink">{node.name}</span>
            <Badge size="sm" variant={node.online ? 'success' : 'muted'}>{node.online ? '在线' : '离线'}</Badge>
            <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{node.last_seen ? `心跳 ${fmtTime(node.last_seen)}` : '没有心跳'}</span>
          </div>
          <p className="zrcin-break mt-1 font-mono text-meta leading-4 text-ink-3">
            {node.scan_node} · 规则 {node.rules_revision || '未同步'} · {node.workspace || '工作目录未知'}
          </p>
        </div>
      ))}
    </div>
  )
}

export function TunnelView() {
  const nodes = usePoll(api.pierNodes, 10000)
  const tunnel = usePoll(api.pierTunnel, 10000)
  const loading = (nodes.loading || tunnel.loading) && !nodes.data && !tunnel.data
  const error = nodes.error || tunnel.error

  return (
    <Page
      title="隧道"
      meta={tunnel.data?.relay ? tunnel.data.relay.addr : '未配置中继'}
    >
      <div data-testid="tunnel-view" className="space-y-4">
        {error && (
          <Callout tone="destructive">
            {error}
            <Button
              size="xs"
              variant="outline"
              className="ml-2"
              onClick={() => { nodes.reload(); tunnel.reload() }}
            >
              重试
            </Button>
          </Callout>
        )}
        {loading ? (
          <div className="zrcin-panel rounded-xl p-4"><SkeletonList count={3} /></div>
        ) : !tunnel.data?.relay ? (
          <EmptyState
            icon={Waypoints}
            title="还没有经中继的部署"
            description="用一键部署远程节点（POST /api/pier/deploy-node）之后，这里显示控制面、隧道引擎、中继与节点之间的代理关系。"
          />
        ) : (
          <>
            {!tunnel.data.published?.alive && (
              <Callout tone="warning" icon={<AlertTriangle className="h-4 w-4" />}>
                发布进程没有在跑：重新部署或对节点执行 redeploy 会拉起；实例重启后控制面也会按部署记录自动恢复。
              </Callout>
            )}
            <Panel title="代理关系" extra={<span className="text-caption text-ink-3">控制面 → 引擎 → 中继 → 发布端口 → 节点</span>}>
              <Topology
                relay={tunnel.data.relay}
                forwards={tunnel.data.published?.forwards ?? []}
                nodes={nodes.data?.nodes ?? []}
                alive={Boolean(tunnel.data.published?.alive)}
              />
            </Panel>
            <div className="grid grid-cols-1 gap-3 xl:grid-cols-2">
              <Panel title={`发布端口 · ${tunnel.data.published?.forwards.length ?? 0}`}>
                {tunnel.data.published?.forwards.length
                  ? <ForwardRows forwards={tunnel.data.published.forwards} />
                  : <p className="text-caption text-ink-3">发布进程没有在跑。</p>}
              </Panel>
              <Panel title={`已部署节点 · ${nodes.data?.nodes.length ?? 0}`}>
                {nodes.data?.nodes.length
                  ? <NodeRows nodes={nodes.data.nodes} />
                  : <p className="text-caption text-ink-3">还没有已部署节点。</p>}
              </Panel>
            </div>
          </>
        )}
      </div>
    </Page>
  )
}