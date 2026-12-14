import type { WafPolicyConfig } from './types.ts'

/**
 * WAF 识别策略（4zcontrol/wafpolicy.Config）的前端面：表单草稿与保存内容。
 * 校验的权威在服务端（wafpolicy.Validate）——状态码的范围、同组重复、空白特征、
 * 负的间隔都由服务端指出字段。这里只做文本与数字之间的整形。
 */

/** 镜像 wafpolicy.ConfigVersion：服务端只认这一个配置格式版本。 */
const FORMAT_VERSION = 1

export interface WafPolicyDraft {
  /** 逗号或空白分隔的状态码。 */
  blocked: string
  rateLimited: string
  /** 每行一条特征。 */
  features: string
  /** 出站最小间隔（毫秒）；空串表示不减速。 */
  slowdown: string
}

/** 从清单里的策略回读草稿；未配置的项目得到全空草稿。 */
export function wafPolicyDraft(cfg: WafPolicyConfig | null | undefined): WafPolicyDraft {
  return {
    blocked: (cfg?.blocked_statuses ?? []).join(', '),
    rateLimited: (cfg?.rate_limited_statuses ?? []).join(', '),
    features: (cfg?.challenge_features ?? []).join('\n'),
    slowdown: cfg?.slowdown_ms ? String(cfg.slowdown_ms) : '',
  }
}

/** 状态码按逗号或空白拆开。遇到不是整数的一项就停下并点名它：这一项没法放进
 *  数字数组，静默丢掉等于让操作员以为它保存上了。 */
export function parseStatusCodes(raw: string): { codes: number[]; invalid?: string } {
  const codes: number[] = []
  for (const token of raw.split(/[\s,，]+/).map((part) => part.trim()).filter((part) => part !== '')) {
    const value = Number(token)
    if (!Number.isInteger(value)) return { codes, invalid: token }
    codes.push(value)
  }
  return { codes }
}

/** 特征每行一条：行尾空白去掉，空行不计。行首空白是特征的一部分，保留。 */
export function parseFeatures(raw: string): string[] {
  return raw.split('\n').map((line) => line.trimEnd()).filter((line) => line.trim() !== '')
}

/** 间隔：空串是 0（不减速）；其余必须是 0 或正整数，否则原样点名——放不进
 *  整数字段的输入不能静默当成「不减速」。 */
export function parseSlowdown(raw: string): { ms: number; invalid?: string } {
  const token = raw.trim()
  if (token === '') return { ms: 0 }
  const value = Number(token)
  if (!Number.isInteger(value) || value < 0) return { ms: 0, invalid: token }
  return { ms: value }
}

export interface WafPolicyLists {
  blocked: number[]
  rateLimited: number[]
  features: string[]
  /** parseSlowdown 的结果；0 = 不减速。 */
  slowdown: number
}

/** 保存内容：四项全空发 null（等于未配置）；否则整对象。间隔为 0 时不带
 *  slowdown_ms——清单里这一个字段缺省就是不减速。 */
export function wafPolicyConfig(lists: WafPolicyLists): WafPolicyConfig | null {
  if (lists.blocked.length === 0 && lists.rateLimited.length === 0 && lists.features.length === 0 && lists.slowdown === 0) {
    return null
  }
  return {
    version: FORMAT_VERSION,
    blocked_statuses: lists.blocked,
    rate_limited_statuses: lists.rateLimited,
    challenge_features: lists.features,
    ...(lists.slowdown > 0 ? { slowdown_ms: lists.slowdown } : {}),
  }
}

/** 草稿相对已存策略有没有改动：按保存后的内容比，分隔符与空行的差异不算。 */
export function wafPolicyDirty(base: WafPolicyConfig | null | undefined, draft: WafPolicyDraft): boolean {
  const same = (a: unknown[], b: unknown[] | null | undefined) => JSON.stringify(a) === JSON.stringify(b ?? [])
  return !same(parseStatusCodes(draft.blocked).codes, base?.blocked_statuses)
    || !same(parseStatusCodes(draft.rateLimited).codes, base?.rate_limited_statuses)
    || !same(parseFeatures(draft.features), base?.challenge_features)
    || parseSlowdown(draft.slowdown).ms !== (base?.slowdown_ms ?? 0)
}

/** 识别项（状态码与特征）里有没有任何一条：存着只有间隔的策略时界面不说
 *  「已启用」——没有识别项就没有任何响应会被确认为 WAF，间隔也就不会生效。 */
export function wafPolicyHasEntries(cfg: WafPolicyConfig | null | undefined): boolean {
  return (cfg?.blocked_statuses?.length ?? 0) > 0
    || (cfg?.rate_limited_statuses?.length ?? 0) > 0
    || (cfg?.challenge_features?.length ?? 0) > 0
}
