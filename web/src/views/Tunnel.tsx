import { AlertTriangle, Waypoints } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { TunnelCanvas, TUNNEL_TYPES } from '@/components/TunnelCanvas'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { usePoll, type AsyncState } from '@/lib/hooks'
import type { PierForwardView, PierNodeView } from '@/lib/types'

/**
 * 隧道是实例级的：控制面经 pier 的隧道引擎把 Hub 与控制台两个端口反向发布到
 * 一台中继，已部署节点全部主动出连。本页只读，展示这份代理关系与每个端口的
 * 可达状态；数据来自 /api/pier/tunnel（部署记录 + 运行中的发布）与
 * /api/pier/nodes（节点心跳）。
 */

interface PortRow {
  publish_port: number
  local?: string
  bind?: string
  host?: string
  reachable: boolean | null
  unpublished?: boolean
}

function ForwardRows({ rows }: { rows: PortRow[] }) {
  return (
    <div className="divide-y divide-hairline">
      {rows.map(f => (
        <div key={f.publish_port} data-testid={`tunnel-forward-${f.publish_port}`} className="flex flex-wrap items-center gap-2 py-2 first:pt-0 last:pb-0">
          <span className="font-mono text-caption text-ink">{`:${f.publish_port}`}</span>
          <span className="text-caption text-ink-2">{f.local ?? '—'}</span>
          <span className="font-mono text-meta text-ink-3">{f.bind ? `绑定 ${f.bind}` : '绑定所有地址'}</span>
          {f.host && <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{f.host}</span>}
          {f.unpublished ? (
            <Badge size="sm" variant="muted">未发布</Badge>
          ) : (
            <Badge size="sm" variant={f.reachable === true ? 'success' : f.reachable === false ? 'destructive' : 'muted'}>
              {f.reachable === true ? '已发布' : f.reachable === false ? '不可达' : '无法从本机探测'}
            </Badge>
          )}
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
  // 引擎没在跑时端口面板不清空：按部署记录合成"未发布"行，操作员能看到应当
  // 发布哪些端口，而不是一块空白。
  const portRows = (() => {
    const live = tunnel.data?.published?.forwards
    if (live && live.length > 0) return live.map(f => ({ ...f }))
    const relay = tunnel.data?.relay
    if (!relay) return []
    return [
      { publish_port: relay.hub_port, local: undefined, bind: relay.publish_addr, host: undefined, reachable: null, unpublished: true },
      { publish_port: relay.console_port, local: undefined, bind: relay.publish_addr, host: undefined, reachable: null, unpublished: true },
    ]
  })()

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
            <Panel title="代理关系" extra={<span className="text-caption text-ink-3">拖拽平移 · 滚轮缩放 · 画布右上角复位</span>}>
              <TunnelCanvas
                relay={tunnel.data.relay}
                forwards={tunnel.data.published?.forwards ?? []}
                nodes={nodes.data?.nodes ?? []}
                alive={Boolean(tunnel.data.published?.alive)}
              />
              <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-ink-3">
                <span>颜色=类型：</span>
                {Object.entries(TUNNEL_TYPES).map(([kind, t]) => (
                  <span key={kind} className="inline-flex items-center gap-1">
                    <span className="inline-block h-2 w-2 rounded-sm" style={{ background: t.token }} />
                    {t.label}
                  </span>
                ))}
                <span className="inline-flex items-center gap-1">
                  <span className="inline-block h-2 w-2 rounded-full bg-success" />
                  在线/已发布
                </span>
                <span className="inline-flex items-center gap-1">
                  <span className="inline-block h-2 w-2 rounded-full bg-warning" />
                  离线/不可达
                </span>
              </div>
            </Panel>
            <div className="grid grid-cols-1 gap-3 xl:grid-cols-2">
              <Panel title={`发布端口 · ${portRows.length}`}>
                <ForwardRows rows={portRows} />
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