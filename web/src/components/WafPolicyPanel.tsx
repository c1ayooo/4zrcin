// WAF 识别（4zcontrol/wafpolicy）：项目自己的 WAF 识别策略——哪些响应状态码算
// 封禁、哪些算限流、响应正文里出现哪些特征算挑战页。每条保全下来的 HTTP 观察都
// 按它判定，确认时只停住命中的那一个意图（等人工卡出 WAF 徽标）；停住之后点
// 「继续」的那一轮按出站最小间隔减速。没有预置数值：四项全空等于未配置。读取与
// 保存走项目面的 /api/waf-policy——保存先在服务端整体校验，被拒时 400 带出错
// 字段的原因、原策略不动。
import { useEffect, useState } from 'react'
import { Pencil, Save, X } from 'lucide-react'
import { Badge, Button, Callout, Field, Input, SkeletonCard, Textarea } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import type { AsyncState } from '@/lib/hooks'
import {
  parseFeatures,
  parseSlowdown,
  parseStatusCodes,
  wafPolicyConfig,
  wafPolicyDirty,
  wafPolicyDraft,
  wafPolicyHasEntries,
  type WafPolicyDraft,
} from '@/lib/waf-policy'
import { saveErrorMessage } from '@/lib/scope-fence'
import type { WafPolicyConfig, WafPolicySettings } from '@/lib/types'

export function WafPolicyPanel({ settings, onDirtyChange }: {
  settings: AsyncState<WafPolicySettings>
  onDirtyChange?: (dirty: boolean) => void
}) {
  const view = settings.data
  const [editing, setEditing] = useState(false)

  return (
    <Panel
      data-testid="waf-policy-card"
      title="WAF 识别"
      extra={
        view && !editing ? (
          <Button size="xs" variant="outline" onClick={() => setEditing(true)}>
            <Pencil className="h-3.5 w-3.5" /> 编辑
          </Button>
        ) : undefined
      }
      bodyClassName="@container space-y-3"
    >
      {settings.loading && !settings.data ? (
        <SkeletonCard />
      ) : settings.error ? (
        <Callout tone="destructive">WAF 识别策略没读到：{settings.error}</Callout>
      ) : (
        <>
          {view?.waf_policy_error && (
            <Callout tone="warning">已保存的策略没有通过校验，判定按未配置处理：{view.waf_policy_error}</Callout>
          )}
          {view && editing ? (
            <WafPolicyEditor
              base={view.waf_policy}
              onDirty={onDirtyChange}
              // 保存的响应就是新的策略：直接写回卡片，不再读一遍。
              onDone={(saved) => { settings.setData(saved); setEditing(false) }}
              onCancel={() => setEditing(false)}
            />
          ) : view ? (
            <WafPolicyReadonly cfg={view.waf_policy} />
          ) : null}
        </>
      )}
    </Panel>
  )
}

function WafPolicyReadonly({ cfg }: { cfg: WafPolicyConfig | null }) {
  const entries = wafPolicyHasEntries(cfg)
  const slowdown = cfg?.slowdown_ms ?? 0
  return (
    <div className="space-y-2" data-testid="waf-policy-readonly">
      {!cfg ? (
        <Badge size="sm" variant="outline">未配置</Badge>
      ) : entries ? (
        <Badge size="sm" variant="success">已启用</Badge>
      ) : (
        <Badge size="sm" variant="muted">空策略</Badge>
      )}
      {cfg && entries ? (
        <dl className="divide-y divide-hairline">
          <PolicyRow term="封禁状态码" values={(cfg.blocked_statuses ?? []).map(String)} />
          <PolicyRow term="限流状态码" values={(cfg.rate_limited_statuses ?? []).map(String)} />
          <PolicyRow term="挑战页特征" values={cfg.challenge_features ?? []} />
          {slowdown > 0 && <PolicyRow term="出站最小间隔" values={[`${slowdown} 毫秒`]} />}
        </dl>
      ) : (
        <p className="text-caption text-ink-3">
          {cfg
            ? slowdown > 0
              ? `识别项都是空的：不会有任何响应被确认为 WAF，出站最小间隔 ${slowdown} 毫秒不会生效。`
              : '识别项都是空的：不会有任何响应被确认为 WAF。'
            : '未配置：不识别 WAF，任何响应都不停驻意图。'}
        </p>
      )}
    </div>
  )
}

function PolicyRow({ term, values }: { term: string; values: string[] }) {
  return (
    <div className="grid gap-1 py-2 first:pt-0 last:pb-0 @xl:grid-cols-[5.5rem_minmax(0,1fr)] @xl:gap-3">
      <dt className="text-caption font-medium text-ink-3">{term}</dt>
      <dd className="min-w-0 text-ui text-ink-2">
        {values.length === 0 ? (
          <span className="text-ink-3">无</span>
        ) : (
          <ul className="space-y-0.5">
            {values.map((value, index) => (
              <li key={`${index}:${value}`} className="zrcin-break font-mono">{value}</li>
            ))}
          </ul>
        )}
      </dd>
    </div>
  )
}

function WafPolicyEditor({ base, onDone, onCancel, onDirty }: {
  base: WafPolicyConfig | null
  onDone: (saved: WafPolicySettings) => void
  onCancel: () => void
  onDirty?: (dirty: boolean) => void
}) {
  const [draft, setDraft] = useState<WafPolicyDraft>(() => wafPolicyDraft(base))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const patch = (change: Partial<WafPolicyDraft>) => setDraft((current) => ({ ...current, ...change }))

  const blocked = parseStatusCodes(draft.blocked)
  const rateLimited = parseStatusCodes(draft.rateLimited)
  const slowdown = parseSlowdown(draft.slowdown)
  const lists = { blocked: blocked.codes, rateLimited: rateLimited.codes, features: parseFeatures(draft.features), slowdown: slowdown.ms }
  // 一个不是整数的记号放不进状态码数组：这里先说出来，不让它静默消失。
  const unparsable = blocked.invalid ?? rateLimited.invalid
  const dirty = wafPolicyDirty(base, draft)

  useEffect(() => {
    onDirty?.(dirty)
    return () => onDirty?.(false)
  }, [dirty, onDirty])

  async function save() {
    if (busy || unparsable || slowdown.invalid) return
    setBusy(true)
    setError('')
    try {
      onDone(await api.saveWafPolicy(wafPolicyConfig(lists)))
    } catch (e) {
      setError(saveErrorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3" data-testid="waf-policy-editor">
      <div className="grid min-w-0 gap-3 @md:grid-cols-2">
        <Field label="视为封禁的状态码" hint="逗号分隔，如 403">
          <Input
            aria-label="WAF 封禁状态码"
            spellCheck={false}
            autoCapitalize="none"
            placeholder="403"
            value={draft.blocked}
            onChange={(e) => patch({ blocked: e.target.value })}
          />
        </Field>
        <Field label="视为限流的状态码" hint="逗号分隔，如 429">
          <Input
            aria-label="WAF 限流状态码"
            spellCheck={false}
            autoCapitalize="none"
            placeholder="429"
            value={draft.rateLimited}
            onChange={(e) => patch({ rateLimited: e.target.value })}
          />
        </Field>
      </div>
      <Field label="挑战页特征" hint="每行一条，按子串匹配响应正文">
        <Textarea
          aria-label="WAF 挑战页特征"
          rows={3}
          spellCheck={false}
          placeholder={'请完成安全验证\ncf-mitigated'}
          value={draft.features}
          onChange={(e) => patch({ features: e.target.value })}
        />
      </Field>
      <Field label="出站最小间隔（毫秒）" hint="WAF 停住后点「继续」的那一轮生效；留空不减速">
        <Input
          aria-label="WAF 出站最小间隔"
          inputMode="numeric"
          spellCheck={false}
          autoCapitalize="none"
          value={draft.slowdown}
          onChange={(e) => patch({ slowdown: e.target.value })}
        />
      </Field>
      {unparsable && <Callout tone="destructive">状态码里有一项不是整数：{unparsable}</Callout>}
      {slowdown.invalid && <Callout tone="destructive">出站最小间隔要留空或填 0 与正整数：{slowdown.invalid}</Callout>}
      {error && <Callout tone="destructive">{error}</Callout>}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="xs" onClick={() => void save()} disabled={busy || !dirty || Boolean(unparsable) || Boolean(slowdown.invalid)}>
          <Save className="h-3.5 w-3.5" /> {busy ? '保存中…' : '保存'}
        </Button>
        <Button size="xs" variant="ghost" onClick={onCancel} disabled={busy}>
          <X className="h-3.5 w-3.5" /> 取消
        </Button>
      </div>
    </div>
  )
}
