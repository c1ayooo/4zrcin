import { useRef, useState, type ChangeEvent } from 'react'
import { Trash2, Upload } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList, useConfirm } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { ApiError, api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'

/**
 * 技能库: the instance skills directory (<数据目录>/skills/<名字>/SKILL.md) that
 * every dispatch resolves an intent's skills field against. Upload takes a zip
 * whose SKILL.md names the skill; a duplicate is a 409 the panel turns into an
 * explicit overwrite confirm. Delete is a destructive confirm — the embedded
 * skills are restored by the next control-plane start, an uploaded one is gone.
 */
export function SkillLibrary() {
  const library = useLoad(api.skills, [])
  const confirm = useConfirm()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const fileRef = useRef<HTMLInputElement>(null)
  const pending = useRef<File | null>(null)
  const skills = library.data ?? []

  async function upload(file: File, overwrite: boolean) {
    setBusy(true); setError(''); setNotice('')
    try {
      const result = await api.uploadSkill(file, overwrite)
      setNotice(`已安装技能 ${result.skill.name}。`)
      await library.reload()
    } catch (e) {
      if (e instanceof ApiError && e.code === 'skill_exists') {
        if (await confirm({
          title: '已存在同名技能，覆盖？',
          description: `${e.message}覆盖会整目录替换同名技能。`,
          confirmLabel: '覆盖',
          destructive: true,
        })) {
          await upload(file, true)
          return
        }
        setNotice('未覆盖，保留已存在的同名技能。')
      } else {
        setError(e instanceof Error ? e.message : String(e))
      }
    } finally { setBusy(false) }
  }

  function pickFile() { fileRef.current?.click() }

  async function onFile(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    if (!file.name.toLowerCase().endsWith('.zip')) {
      setError('技能包是 zip 压缩包（里面有 SKILL.md）。')
      return
    }
    pending.current = file
    await upload(file, false)
    pending.current = null
  }

  async function remove(name: string) {
    if (!(await confirm({
      title: `删除技能「${name}」？`,
      description: '从技能库整目录移除；已派发的意图不受影响，之后的派发无法再选它。',
      confirmLabel: '删除',
      destructive: true,
    }))) return
    setBusy(true); setError(''); setNotice('')
    try {
      await api.deleteSkill(name)
      setNotice(`已删除技能 ${name}。`)
      await library.reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally { setBusy(false) }
  }

  return <Panel
    title="技能库"
    extra={<Badge variant="outline" size="sm">{skills.length > 0 ? `${skills.length} 个技能` : '库为空'}</Badge>}
    bodyClassName="@container space-y-3"
    data-testid="skill-library"
  >
    <p className="text-body text-ink-2">
      技能在派发时按名字随意图交给executor。管理这里是实例级的技能库，内置技能随二进制提供。
    </p>
    <input
      ref={fileRef}
      type="file"
      accept=".zip,application/zip"
      className="hidden"
      aria-hidden="true"
      tabIndex={-1}
      onChange={(e) => void onFile(e)}
    />
    <div className="flex flex-wrap items-center gap-2">
      <Button size="sm" variant="outline" onClick={pickFile} loading={busy} loadingLabel="上传技能包（zip）">
        <Upload className="h-3.5 w-3.5" aria-hidden="true" />
        上传技能包（zip）
      </Button>
      <Button size="sm" variant="ghost" onClick={() => library.reload()} disabled={busy || library.refreshing}>
        刷新
      </Button>
    </div>
    {library.loading && !library.data ? <SkeletonList count={3} /> : skills.length === 0 ? (
      <EmptyState compact title="技能库为空" description="上传一个含 SKILL.md 的 zip。" />
    ) : (
      <ul className="space-y-1.5">
        {skills.map(skill => (
          <li key={skill.name} className="zrcin-hover-row flex items-start gap-2 rounded-lg border border-hairline px-3 py-2">
            <span className="min-w-0 flex-1">
              <span className="flex items-center gap-2">
                <span className="truncate font-mono text-caption text-ink-1">{skill.name}</span>
                {skill.builtin && <Badge size="sm" variant="muted">内置</Badge>}
              </span>
              {skill.description && <span className="zrcin-break block text-caption text-ink-3">{skill.description}</span>}
            </span>
            {!skill.builtin && (
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`删除技能 ${skill.name}`}
                title={`删除技能 ${skill.name}`}
                disabled={busy}
                onClick={() => void remove(skill.name)}
              >
                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            )}
          </li>
        ))}
      </ul>
    )}
    <div aria-live="polite" className="space-y-2">
      {notice && <Callout tone="success">{notice}</Callout>}
      {error && <Callout tone="destructive">{error}</Callout>}
      {library.error && <Callout tone="destructive">读取技能库失败：{library.error}</Callout>}
    </div>
  </Panel>
}
