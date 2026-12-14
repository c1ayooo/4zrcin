import type { RunWindowConfig } from './types.ts'

/**
 * 运行窗口（4zcontrol/runwindow.Config）的前端面：表单草稿、保存内容与页头徽标
 * 文案。校验的权威在服务端（runwindow.Validate），这里只做让表单能工作的最小
 * 整形；版本号由保存固定写入，表单不暴露。
 */

/** 镜像 runwindow.FormatVersion：服务端只认这一个配置格式版本。 */
const FORMAT_VERSION = 1

export interface RunWindowDraft {
  enabled: boolean
  start_time: string
  pause_time: string
  time_zone: string
}

/** 从清单配置回读草稿；没配置的项目得到全空草稿（等于没有窗口）。 */
export function runWindowDraft(cfg: RunWindowConfig | null | undefined): RunWindowDraft {
  return {
    enabled: cfg?.enabled ?? false,
    start_time: cfg?.start_time ?? '',
    pause_time: cfg?.pause_time ?? '',
    time_zone: cfg?.time_zone ?? '',
  }
}

/** 一切为空的草稿等于「没有窗口」。 */
export function runWindowIsEmpty(draft: RunWindowDraft): boolean {
  return !draft.enabled && draft.start_time.trim() === '' && draft.pause_time.trim() === '' && draft.time_zone.trim() === ''
}

/** 草稿相对已存配置有没有改动。首尾空白不算：保存会去掉它们。 */
export function runWindowDirty(base: RunWindowConfig | null | undefined, draft: RunWindowDraft): boolean {
  const saved = runWindowDraft(base)
  return draft.enabled !== saved.enabled
    || draft.start_time.trim() !== saved.start_time
    || draft.pause_time.trim() !== saved.pause_time
    || draft.time_zone.trim() !== saved.time_zone
}

/** 保存内容：全空清配置（null），否则整对象。version 固定为当前格式版本。 */
export function runWindowConfig(draft: RunWindowDraft): RunWindowConfig | null {
  if (runWindowIsEmpty(draft)) return null
  return {
    version: FORMAT_VERSION,
    enabled: draft.enabled,
    start_time: draft.start_time.trim(),
    pause_time: draft.pause_time.trim(),
    time_zone: draft.time_zone.trim(),
  }
}

/** 窗口外徽标：只认 run_window 这个机器码。 */
export function runWindowBadgeText(kind: string): string | undefined {
  return kind === 'run_window' ? '窗口外' : undefined
}
