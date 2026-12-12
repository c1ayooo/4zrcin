// The instance Hub's self-report and the entry to its own web UI, mounted at
// the top of the 节点 tab (internal/api/hubadmin.go). The Hub UI logs in
// through a form — the address alone carries no credential — so the entry opens
// the URL and the access token is a separate 显示/复制 control. The token
// equals a shell on this machine: it is fetched only on request and never
// rendered into the page by default.

import { useState } from 'react'
import { ExternalLink, KeyRound, RefreshCw } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  StatusIndicator,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { useCopyFeedback } from '@/lib/use-copy-feedback'
import type { HubAppEntry } from '@/lib/types'

export function HubCard() {
  const status = usePoll(() => api.hubStatus(), 15000)
  const [entry, setEntry] = useState<HubAppEntry | null>(null)
  const [entryError, setEntryError] = useState('')
  const { feedback, copy } = useCopyFeedback()

  // On demand only: answering the entry endpoint hands the Hub token out.
  async function ensureEntry(): Promise<HubAppEntry | null> {
    setEntryError('')
    try {
      const got = await api.hubApp()
      setEntry(got)
      return got
    } catch (e) {
      setEntryError(e instanceof Error ? e.message : String(e))
      return null
    }
  }

  async function openUI() {
    const got = await ensureEntry()
    if (got) window.open(got.base_url, '_blank', 'noopener,noreferrer')
  }

  // 供应商有默认值而模型名没有：空配置下不能把 undefined 拼到界面上。
  const model = status.data
    ? status.data.llm_provider && status.data.llm_model
      ? `${status.data.llm_provider} / ${status.data.llm_model}`
      : '模型未配置'
    : ''

  // Hub 自报的是本地 provider 状态，不代表节点实际推理模型可用性。
  const localModel = status.data
    ? status.data.llm_available
      ? { status: 'success' as const, label: 'Hub 本地模型已加载' }
      : { status: 'warning' as const, label: 'Hub 本地模型未加载' }
    : null

  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-hairline bg-surface-1 px-3.5 py-2 sm:px-6">
      <span className="zrcin-eyebrow">Hub</span>
      {status.loading && <Skeleton className="h-4 w-56" />}
      {!status.loading && status.data && (
        <>
          {localModel && (
            <StatusIndicator compact status={localModel.status} label={localModel.label} />
          )}
          <span className="zrcin-mono text-caption text-ink-2" title={model}>
            {model}
          </span>
          {status.data.version && (
            <span className="zrcin-mono text-caption text-ink-3">{status.data.version}</span>
          )}
          {!status.data.config_loaded && <Badge size="sm" variant="warning">配置未加载</Badge>}
          <span className="zrcin-nums zrcin-mono text-caption text-ink-3">
            节点 {status.data.agents}
          </span>
          <span
            className="zrcin-break zrcin-mono min-w-0 text-caption text-ink-3"
            title={status.data.config_path}
          >
            {status.data.config_path}
          </span>
        </>
      )}
      <div className="ml-auto flex items-center gap-2">
        <Button variant="outline" size="xs" onClick={() => void openUI()}>
          <ExternalLink className="h-3 w-3" aria-hidden="true" /> 打开 Hub 界面
        </Button>
        <Popover>
          <PopoverTrigger asChild>
            <Button variant="ghost" size="xs" onClick={() => void ensureEntry()}>
              <KeyRound className="h-3 w-3" aria-hidden="true" /> 访问令牌
            </Button>
          </PopoverTrigger>
          <PopoverContent className="w-80" align="end">
            <div className="space-y-2">
              <p className="text-caption text-ink-2">{entry?.note ?? '正在读取令牌…'}</p>
              {entry && (
                <>
                  <code className="zrcin-break zrcin-mono block rounded bg-surface-2 p-2 text-caption select-all">
                    {entry.token}
                  </code>
                  <div className="flex justify-end">
                    <Button
                      size="xs"
                      variant="soft"
                      onClick={() => void copy(entry.token, 'hub-token')}
                    >
                      {feedback?.key === 'hub-token'
                        ? feedback.status === 'ok'
                          ? '已复制'
                          : '复制失败，请手动选择'
                        : '复制'}
                    </Button>
                  </div>
                </>
              )}
            </div>
          </PopoverContent>
        </Popover>
        <Button
          variant="ghost"
          size="icon-xs"
          aria-label="刷新 Hub 状态"
          onClick={status.reload}
          disabled={status.loading || status.refreshing}
        >
          <RefreshCw className={cn('h-3 w-3', status.refreshing && 'motion-safe:animate-spin')} />
        </Button>
      </div>
      {(status.error || entryError) && (
        <Callout tone="destructive" className="w-full basis-full">
          {status.error || entryError}
          <Button size="xs" variant="outline" className="ml-2" onClick={status.reload}>
            重试
          </Button>
        </Callout>
      )}
    </div>
  )
}
