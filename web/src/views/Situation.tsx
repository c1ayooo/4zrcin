import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import type { BoardResponse } from '@/lib/types'
import { Page } from '@/components/Page'
import { buildForgePayload, readActorColors } from '@/situation/forge-data'
import { ForgeSituation } from '@/situation/forge/ForgeSituation'

/**
 * 运行态势：FORGE 视界熔炉的 React 实现，数据来自当前项目的真实账本。
 *
 * 页面本身是普通项目页：左侧栏与项目导航照常可用。按 F（或页内的「全屏」）
 * 进入沉浸态——隐藏侧栏并请求浏览器全屏，Esc 退回带侧栏的页面，不离开路由。
 * 版式与 vendored 页 1:1；面板由 React 直接渲染，不再经 postMessage。
 */
export function Situation({
  board,
  projectID,
  projectName,
  onImmersiveChange,
}: {
  board?: BoardResponse
  projectID?: string
  projectName?: string
  onImmersiveChange?: (open: boolean) => void
}) {
  const boxRef = useRef<HTMLDivElement>(null)
  const immersiveRef = useRef(false)
  const [immersive, setImmersive] = useState(false)
  const changes = usePoll(() => api.changes({ limit: 50 }), 5000)
  const usage = usePoll(() => api.usageBreakdown(), 15000)
  // The aggregate usage bucket has no per-executor split; real runs do.
  const runs = usePoll(() => api.runs(), 15000)
  const payload = useMemo(
    () =>
      buildForgePayload({
        board,
        changes: changes.data?.changes,
        usage: usage.data,
        runs: runs.data,
        projectID,
        projectName,
        colors: readActorColors(),
      }),
    [board, changes.data, usage.data, runs.data, projectID, projectName],
  )

  const applyImmersive = useCallback(
    (next: boolean) => {
      if (immersiveRef.current === next) return
      immersiveRef.current = next
      setImmersive(next)
      onImmersiveChange?.(next)
      try {
        if (next) {
          Promise.resolve(boxRef.current?.requestFullscreen?.()).catch(() => {})
        } else if (typeof document !== 'undefined' && document.fullscreenElement) {
          Promise.resolve(document.exitFullscreen?.()).catch(() => {})
        }
      } catch {
        /* 浏览器拒绝全屏（非用户手势）时，页面内仍按沉浸态渲染 */
      }
    },
    [onImmersiveChange],
  )

  useEffect(() => {
    const typing = (target: EventTarget | null) => {
      const el = target as HTMLElement | null
      if (!el) return false
      return el.isContentEditable || el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT'
    }
    const onKey = (event: KeyboardEvent) => {
      if (typing(event.target)) return
      if (event.key === 'f' || event.key === 'F') {
        event.preventDefault()
        applyImmersive(!immersiveRef.current)
      } else if (event.key === 'Escape' && immersiveRef.current) {
        applyImmersive(false)
      }
    }
    const onFullscreen = () => {
      if (!document.fullscreenElement) applyImmersive(false)
    }
    window.addEventListener('keydown', onKey)
    document.addEventListener('fullscreenchange', onFullscreen)
    return () => {
      window.removeEventListener('keydown', onKey)
      document.removeEventListener('fullscreenchange', onFullscreen)
      applyImmersive(false)
    }
  }, [applyImmersive])

  return (
    <Page
      title="运行态势"
      meta={payload ? <>快照 {payload.generated_at.slice(11, 19)}</> : undefined}
      scroll={false}
    >
      <div
        ref={boxRef}
        className={immersive ? 'zrcin-view-enter fixed inset-0 z-50 bg-background' : 'zrcin-view-enter relative h-full w-full'}
        data-testid="situation-forge"
      >
        {payload ? (
          <ForgeSituation
            payload={payload}
            immersive={immersive}
            onToggleImmersive={() => applyImmersive(!immersiveRef.current)}
          />
        ) : (
          <div className="flex h-full w-full items-center justify-center bg-background">
            <p className="text-caption text-ink-3">等待项目账本…</p>
          </div>
        )}
      </div>
    </Page>
  )
}
