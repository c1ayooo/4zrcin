import type { ProjectInfo, RunWindowConfig } from './types.ts'

/**
 * 运行窗口（4zcontrol/runwindow.Config）的前端面：表单草稿、保存补丁与页头
 * 徽标文案。校验的权威在服务端（runwindow.Validate），这里只做让表单能工作的
 * 最小整形；版本号由补丁固定写入，表单不暴露它。
 */

export interface RunWindowDraft {
  enabled: boolean
  start_time: string
  pause_time: string
  time_zone: string
}

/** 一切为空的草稿等于「没有窗口」，保存时发送 null 清掉清单里的配置。 */
export function runWindowDraft(p: ProjectInfo): RunWindowDraft {
  const cfg = p.run_window
  return {
    enabled: cfg?.enabled ?? false,
    start_time: cfg?.start_time ?? '',
    pause_time: cfg?.pause_time ?? '',
    time_zone: cfg?.time_zone ?? '',
  }
}

export function runWindowIsEmpty(draft: RunWindowDraft): boolean {
  return !draft.enabled && draft.start_time.trim() === '' && draft.pause_time.trim() === '' && draft.time_zone.trim() === ''
}

/** 只在草稿与基线不同时产生字段；全空清配置（null），否则整对象提交。 */
export function runWindowPatch(previous: RunWindowDraft, draft: RunWindowDraft):
  { run_window: RunWindowConfig | null } | Record<string, never> {
  if (draft.enabled === previous.enabled && draft.start_time === previous.start_time &&
    draft.pause_time === previous.pause_time && draft.time_zone === previous.time_zone) {
    return {}
  }
  if (runWindowIsEmpty(draft)) {
    return { run_window: null }
  }
  return {
    run_window: {
      version: 1,
      enabled: draft.enabled,
      start_time: draft.start_time.trim(),
      pause_time: draft.pause_time.trim(),
      time_zone: draft.time_zone.trim(),
    },
  }
}

/** 页头「模型异常」按类细分：只认码，码缺省回退到通用文案。 */
export function modelFaultBadgeText(kind: string, faultClass?: string): string | undefined {
  if (kind !== 'provider_fault') return undefined
  switch (faultClass) {
    case 'quota': return '模型额度耗尽'
    case 'timeout': return '模型请求超时'
    case 'auth': return '模型认证被拒'
    default: return '模型异常'
  }
}

/** 窗口外徽标：只认 run_window 这个机器码。 */
export function runWindowBadgeText(kind: string): string | undefined {
  return kind === 'run_window' ? '窗口外' : undefined
}
