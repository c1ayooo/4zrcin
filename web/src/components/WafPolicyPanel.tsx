import { useEffect, useRef, useState } from 'react'
import { Badge, Button, Callout, Field, Input, Textarea } from '@cyber/ui'
import { Panel } from './Page'
import { api } from '@/lib/api'
import type { ProjectInfo, WafPolicyConfig } from '@/lib/types'

/**
 * The project's WAF identification policy. Three operator inputs — the status
 * codes treated as an outright block, the ones treated as throttling, and the
 * challenge-page feature strings (one per line, substring match). No numbers
 * are preset: an all-empty save means nothing can be confirmed, the same
 * no-fence outcome as not configuring. Saving follows the dispatch-defaults
 * card's draft/baseline pattern; clearing the policy is a null save.
 */
export function WafPolicyPanel({ project, onSaved, onDirty }: {
  project: ProjectInfo
  onSaved: () => void
  onDirty: (id: string, dirty: boolean) => void
}) {
  const stored = project.waf_policy
  const baseline = useRef(draftOf(stored))
  const [draft, setDraft] = useState(baseline.current)
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const dirty = draft.blocked !== baseline.current.blocked
    || draft.rateLimited !== baseline.current.rateLimited
    || draft.features !== baseline.current.features
    || draft.slowdown !== baseline.current.slowdown

  useEffect(() => {
    const incoming = draftOf(project.waf_policy)
    baseline.current = incoming
    setDraft(incoming)
  }, [project])

  useEffect(() => { onDirty(project.id, dirty) }, [project.id, dirty, onDirty])
  useEffect(() => () => onDirty(project.id, false), [project.id, onDirty])

  async function save(clear: boolean) {
    if (lock.current) return
    lock.current = true
    setBusy(true); setError(''); setNote('')
    try {
      const policy: WafPolicyConfig = {
        version: 1,
        blocked_statuses: parseCodes(draft.blocked),
        rate_limited_statuses: parseCodes(draft.rateLimited),
        challenge_features: draft.features.split('\n').map(line => line.trimEnd()).filter(line => line.trim() !== ''),
      }
      const slowdown = parseSlowdown(draft.slowdown)
      if (slowdown > 0) policy.slowdown_ms = slowdown
      const body = clear ? { waf_policy: null } : { waf_policy: policy }
      const saved = await api.updateProject(project.id, body)
      baseline.current = draftOf(saved.waf_policy)
      setDraft(baseline.current)
      setNote(clear ? '已停用识别。' : '已保存。识别在后续捕获的流量上生效。')
      onSaved()
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { lock.current = false; setBusy(false) }
  }

  const invalidStored = stored != null && project.waf_policy_error !== undefined && project.waf_policy_error !== ''
  return <Panel
    title="WAF 识别"
    extra={dirty ? <Badge variant="warning" size="sm">未保存</Badge> : undefined}
    bodyClassName="@container space-y-4"
  >
    {invalidStored && (
      <Callout tone="warning">
        已保存的 waf_policy 未通过校验，判定按未配置处理：{project.waf_policy_error}
      </Callout>
    )}
    <fieldset disabled={busy} className="min-w-0 space-y-4">
      <div className="grid min-w-0 gap-4 @md:grid-cols-2">
        <Field label="视为封禁的状态码" hint="逗号分隔，如 403；留空表示没有封禁码">
          <Input aria-label={`${project.name} 的 WAF 封禁状态码`} spellCheck={false} autoCapitalize="none" value={draft.blocked} placeholder="403"
            onChange={e => setDraft(current => ({ ...current, blocked: e.target.value }))} />
        </Field>
        <Field label="视为限流的状态码" hint="逗号分隔，如 429；留空表示没有限流码">
          <Input aria-label={`${project.name} 的 WAF 限流状态码`} spellCheck={false} autoCapitalize="none" value={draft.rateLimited} placeholder="429"
            onChange={e => setDraft(current => ({ ...current, rateLimited: e.target.value }))} />
        </Field>
      </div>
      <Field label="挑战页特征" hint="每行一条，按子串匹配响应正文；留空表示不识别挑战页">
        <Textarea aria-label={`${project.name} 的 WAF 挑战页特征`} rows={3} spellCheck={false} value={draft.features} placeholder={'请完成安全验证\ncf-mitigated'}
          onChange={e => setDraft(current => ({ ...current, features: e.target.value }))} />
      </Field>
      <Field label="出站最小间隔（毫秒）" hint="继续派发的那一轮出站串行并保持该间隔；留空表示不减速">
        <Input aria-label={`${project.name} 的 WAF 出站最小间隔`} inputMode="numeric" spellCheck={false} value={draft.slowdown} placeholder="1500"
          onChange={e => setDraft(current => ({ ...current, slowdown: e.target.value }))} />
      </Field>
      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-4">
        <Button size="sm" variant="soft" onClick={() => void save(false)} disabled={!dirty} loading={busy} loadingLabel="保存中…">
          保存 WAF 识别
        </Button>
        <Button size="sm" variant="ghost" disabled={busy || !dirty} onClick={() => { setDraft(baseline.current); setError(''); setNote('') }}>撤销改动</Button>
        {baseline.current.hasConfig && (
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => void save(true)}>停用识别</Button>
        )}
      </div>
    </fieldset>
    <div aria-live="polite" className="space-y-2">
      {note && <Callout tone="success">{note}</Callout>}
      {error && <Callout tone="destructive">保存失败：{error}</Callout>}
    </div>
  </Panel>
}

function draftOf(stored?: WafPolicyConfig | null) {
  return {
    blocked: (stored?.blocked_statuses ?? []).join(', '),
    rateLimited: (stored?.rate_limited_statuses ?? []).join(', '),
    features: (stored?.challenge_features ?? []).join('\n'),
    slowdown: stored?.slowdown_ms ? String(stored.slowdown_ms) : '',
    hasConfig: !!stored,
  }
}

// Status codes are typed free-form; the server names the offending value.
// An empty field means "no statuses in this group", not "invalid".
// The interval is typed free-form; the server names an invalid value.
// Empty or non-numeric means "no slowdown", not 0.
function parseSlowdown(raw: string): number {
  const n = Number(raw.trim())
  return Number.isFinite(n) && n > 0 ? Math.round(n) : 0
}

function parseCodes(raw: string): number[] {
  return raw.split(/[\s,，]+/).map(token => token.trim()).filter(token => token !== '')
    .map(token => Number(token)).filter(n => Number.isFinite(n))
}
