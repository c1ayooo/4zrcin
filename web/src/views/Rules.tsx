import { useEffect, useState } from 'react'
import {
  ArrowUpRight,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  FileCode2,
  FilePlus2,
  Fingerprint,
  Search,
  SquarePen,
  Trash2,
  TriangleAlert,
  Upload,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  EmptyState,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SkeletonList,
  Spinner,
  StatusIndicator,
  Textarea,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { RuleSourcePanel } from '@/components/RuleSourcePanel'
import { api } from '@/lib/api'
import { fmtBytes, severityLabel, severityVariant } from '@/lib/format'
import { useDebounced, useLoad, usePoll } from '@/lib/hooks'
import {
  RULE_BADGE,
  builtinSummary,
  contentName,
  generatedByText,
  handoffRows,
  kindOptionLabel,
  nodeState,
  nodeStatus,
  nodeSyncState,
  nodeSyncSummary,
  originMeta,
  promotable,
  visibleRules,
} from '@/lib/rule-state'
import type { Rule, RuleKind, RuleUploadFile, RuleUploadReport } from '@/lib/types'

type Source = 'all' | 'builtin' | 'instance' | 'generated'

/** An open editor: a new rule, a rewrite, or a built-in saved as an instance rule. */
interface Draft {
  content: string
  category: string
  /** The file name for kinds whose identity is the file. */
  name: string
  /** The instance file being rewritten; absent for a new rule. */
  path?: string
  revision?: string
}

/** One page of the library. Search and paging are the server's: the built-in
 *  layer alone is thousands of rows. */
const PAGE_SIZE = 100

const NO_KINDS: RuleKind[] = []

// Where the content endpoint finds a rule: an instance file by path, a
// built-in by kind and name (a POC/proton id, otherwise the name).
function contentRef(rule: Rule) {
  return { kind: rule.kind, source: rule.origin, path: rule.path, name: contentName(rule) }
}

// One uploaded file's verdict, as the rail shows it. The server explains
// every entry it did not import; the badge only colors what it already said.
const UPLOAD_LABEL: Record<RuleUploadFile['action'], string> = {
  imported: '已导入', skipped: '跳过', conflict: '冲突', failed: '失败',
}
const UPLOAD_BADGE: Record<RuleUploadFile['action'], 'success' | 'warning' | 'danger' | 'muted'> = {
  imported: 'success', skipped: 'muted', conflict: 'warning', failed: 'danger',
}

export function Rules() {
  const confirm = useConfirm()
  const [kind, setKind] = useState('pocs')
  const [source, setSource] = useState<Source>('all')
  const [q, setQ] = useState('')
  const query = useDebounced(q, 200)
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState('')
  // The key of the rule whose detail is open. Empty on first paint: the detail
  // body stays hidden until the operator opens it or picks a row.
  const [openDetail, setOpenDetail] = useState('')
  // The row whose per-node sync panel is open; the status column expands here.
  const [openNodes, setOpenNodes] = useState('')
  const [draft, setDraft] = useState<Draft | null>(null)
  const [importPath, setImportPath] = useState('')
  const [uploadFile, setUploadFile] = useState<File | null>(null)
  const [uploadKind, setUploadKind] = useState('')
  const [uploadCategory, setUploadCategory] = useState('')
  const [uploadReport, setUploadReport] = useState<RuleUploadReport | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  // The kinds come from the shell's registry; the console keeps no second
  // list. Until it arrives the list is not queried, so there is no guess.
  const kinds = useLoad(() => api.ruleKinds(), [])
  const kindList = kinds.data?.kinds ?? NO_KINDS
  // The default kind is one the operator can enter: a per-call kind has no
  // list or editor worth opening. POC stays the historical default.
  const defaultKind = kindList.find(item => item.id === 'pocs' && !item.per_call)
    ?? kindList.find(item => !item.per_call)
    ?? kindList[0]
  const currentKind = kindList.find(item => item.id === kind) ?? defaultKind
  const kindID = currentKind?.id ?? ''
  useEffect(() => {
    if (kindList.length === 0) return
    if (kindList.some(item => item.id === kind)) return
    setKind(defaultKind.id)
  }, [kindList, kind, defaultKind])

  const list = useLoad(
    () => (kindID ? api.rules({ kind: kindID, source, q: query, offset, limit: PAGE_SIZE }) : Promise.resolve(null)),
    [kindID, source, query, offset],
  )
  // The node reports each change it applies. A new report is the only reason
  // to read the list again, so the list itself is not polled.
  const node = usePoll(() => api.rulesStatus(), 3000, [])
  const reportedAt = node.data?.state?.updated_at
  const reload = list.reload
  useEffect(() => {
    if (reportedAt) reload()
  }, [reportedAt, reload])

  const rules = list.data?.rules ?? []
  const matched = list.data?.matched ?? rules.length
  const searching = query.trim() !== ''
  const hasPrev = offset > 0
  const hasNext = offset + PAGE_SIZE < matched
  // Every rendered row needs its own key and selection identity. Duplicate
  // keys leave detached DOM rows behind on a kind/source/page switch: they
  // have no backing rule in the new list, so they show nothing and their
  // clicks open nothing. Nameless rows are hidden for the same reason.
  const rows = visibleRules(rules)
  const selectedRow = rows.find(row => row.key === selected) ?? rows[0]
  const current = selectedRow?.rule
  const currentKey = selectedRow?.key ?? ''
  const detailOpen = currentKey !== '' && openDetail === currentKey
  const verdict = current ? nodeState(current) : null
  const page = Math.floor(offset / PAGE_SIZE) + 1
  const pageCount = Math.max(1, Math.ceil(matched / PAGE_SIZE))
  const builtin = builtinSummary(list.data?.builtin?.[kindID])
  const fallback = Boolean(kindID && (list.data?.fallback_kinds ?? []).includes(kindID))
  const rowKind = current ? kindList.find(item => item.id === current.kind) : undefined
  // New kinds' built-ins are names and counts only; their content is not
  // offered, so the detail says so instead of requesting a 404.
  const contentEnabled = Boolean(current && (current.origin !== 'builtin' || rowKind?.builtin_content))

  const content = useLoad(
    () => (current && contentEnabled ? api.ruleContent(contentRef(current)) : Promise.resolve(null)),
    [current?.kind, current?.origin, current?.path, current?.name, current?.id, current?.revision, contentEnabled],
  )

  // The upload kind follows the selected kind until the operator picks one.
  const uploadKindID = uploadKind || kindID
  const uploadKindSpec = kindList.find(item => item.id === uploadKindID)
  const accept = [...new Set(kindList.flatMap(item => item.extensions))].join(',') + ',.zip,.tar.gz,.tgz'

  async function act(action: () => Promise<unknown>, message: string) {
    setBusy(true); setError(''); setNotice('')
    try {
      await action()
      reload()
      setNotice(message)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  function switchKind(next: string) { setKind(next); setOffset(0) }
  function switchSource(next: Source) { setSource(next); setOffset(0) }
  function search(next: string) { setQ(next); setOffset(0) }

  function startNew() {
    // A per-call kind never enters the library; the picker disables it, and
    // the button stays inert if a stale page still has one selected.
    if (currentKind?.per_call) return
    setError(''); setNotice('')
    setDraft({ content: currentKind?.example ?? '', category: currentKind?.routes?.[0] ?? 'custom', name: '' })
  }
  function startEdit() {
    if (!current || !content.data) return
    setError(''); setNotice('')
    setDraft({ content: content.data.content, category: '', name: '', path: current.path, revision: current.revision })
  }
  function startCopy() {
    if (!content.data) return
    setError(''); setNotice('')
    setDraft({ content: content.data.content, category: 'custom', name: '' })
  }

  async function save() {
    if (!draft) return
    // "Saved" is all the console can say: whether the node runs it is the
    // node's word, and the row shows it.
    await act(async () => {
      await api.saveRule(
        draft.path
          ? { path: draft.path, content: draft.content, revision: draft.revision }
          : { kind: kindID, name: draft.name.trim() || undefined, category: draft.category, content: draft.content },
        Boolean(draft.path),
      )
    }, '已保存。')
    setDraft(null)
  }

  async function remove() {
    if (!current || current.origin === 'builtin' || !current.path || !current.revision) return
    const path = current.path
    const revision = current.revision
    // A file can hold several entries; they go together.
    const inFile = rules.filter(rule => rule.path === path).length
    if (!await confirm({
      title: '删除这条规则？',
      description: [
        inFile > 1 ? `这个文件里有 ${inFile} 条，会一起删除。` : '文件从规则库移除。',
        current.covers_builtin ? '被它覆盖的内置规则会回来。' : '',
        '节点在下一次工具调用时按新的规则集运行。',
      ].filter(Boolean).join(''),
      confirmLabel: '删除',
      destructive: true,
    })) return
    setSelected('')
    await act(() => api.deleteRule(path, revision), '已删除。')
  }

  async function promote() {
    if (!current || !current.path || !current.revision) return
    setSelected('')
    await act(
      () => api.promoteRule(current.path!, current.revision!),
      '已转正为操作员规则。',
    )
  }

  // One upload, planned on the server: every entry comes back with an
  // explicit verdict. A conflict keeps the file selected, because the
  // operator resolves it by re-sending the same file with overwrite.
  async function runUpload(overwrite = false) {
    if (!uploadFile) {
      setError('选择要上传的规则文件或压缩包')
      return
    }
    setBusy(true); setError(''); setNotice('')
    try {
      const res = await api.uploadRules(uploadFile, {
        kind: uploadKindID,
        category: uploadKindSpec?.category
          ? (uploadCategory.trim() || undefined)
          : uploadKindSpec?.routes?.length
            ? (uploadCategory || uploadKindSpec.routes[0])
            : undefined,
        overwrite,
      })
      setUploadReport(res)
      setOffset(0)
      reload()
      if (res.conflicts > 0) return
      setUploadFile(null)
      setUploadCategory('')
      setNotice(`导入 ${res.imported}，跳过 ${res.skipped}${res.errors?.length ? `：${res.errors.join('；')}` : ''}`)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function runImport() {
    if (!importPath.trim()) {
      setError('需要规则文件或目录的路径')
      return
    }
    setBusy(true); setError(''); setNotice('')
    try {
      const res = await api.importRules(importPath.trim())
      setImportPath('')
      setOffset(0)
      reload()
      setNotice(`导入 ${res.imported ?? 0}，跳过 ${res.skipped ?? 0}${res.errors?.length ? `：${res.errors.join('；')}` : ''}`)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const status = nodeStatus(node.data)
  const nodeRows = node.data?.nodes ?? []
  const nodeSummary = nodeSyncSummary(nodeRows)
  const handoffs = handoffRows(node.data?.state)
  const origin = current ? originMeta(current.origin) : null

  return (
    <Page
      title="规则库"
      status={<>
        {status && <StatusIndicator status={status.status} label={status.label} compact />}
        {nodeSummary && <StatusIndicator status={nodeSummary.status} label={nodeSummary.label} compact />}
      </>}
      subtitle={`${matched} 条${searching ? ' · 搜索结果' : ''}`}
      actions={!draft && (
        <Button
          size="sm"
          data-testid="rule-new"
          disabled={busy || kindList.length === 0 || Boolean(currentKind?.per_call)}
          onClick={startNew}
        >
          <SquarePen className="h-3.5 w-3.5" />新增规则
        </Button>
      )}
    >
      {/* Split at lg, not xl: with a 100-row page the detail rail sat below
          the whole list until 1280px, so "select a row → read it" crossed
          thousands of pixels on every laptop-width viewport. */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <div className="min-w-0 space-y-3 lg:col-span-2">
          {/* One h-8 toolbar: kind, source, search. */}
          <div className="flex flex-wrap items-center gap-2">
            <Select value={kindID} onValueChange={switchKind} disabled={busy || kindList.length === 0}>
              <SelectTrigger className="h-8 w-52" aria-label="规则种类">
                <span>{currentKind?.label ?? '读取种类…'}</span>
              </SelectTrigger>
              <SelectContent>
                {kindList.map(item => (
                  <SelectItem key={item.id} value={item.id} disabled={item.per_call}>
                    {kindOptionLabel(item, list.data?.builtin?.[item.id])}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <span className="mx-0.5 hidden h-4 w-px bg-hairline sm:block" />
            <Chip active={source === 'all'} onClick={() => switchSource('all')}>全部</Chip>
            <Chip active={source === 'builtin'} onClick={() => switchSource('builtin')}>内置</Chip>
            <Chip active={source === 'instance'} onClick={() => switchSource('instance')}>本实例</Chip>
            <Chip active={source === 'generated'} onClick={() => switchSource('generated')}>执行者生成</Chip>
            <div className="relative min-w-[160px] flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" aria-hidden="true" />
              <Input
                value={q}
                onChange={(e) => search(e.target.value)}
                placeholder="搜索名称 / id / 标签 / 文件"
                className="h-8 pl-8 text-[12px]"
                aria-label="搜索规则"
                type="search"
                inputMode="search"
                enterKeyHint="search"
                autoComplete="off"
                spellCheck={false}
              />
            </div>
            {searching && (
              <Button size="xs" variant="ghost" onClick={() => search('')}>清空</Button>
            )}
          </div>

          {kinds.error && (
            <div role="alert">
              <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                  <span className="min-w-0 zrcin-break">读取种类失败：{kinds.error}</span>
                  <Button size="xs" variant="outline" disabled={kinds.loading} onClick={kinds.reload}>重试</Button>
                </div>
              </Callout>
            </div>
          )}
          {list.error && (
            <div role="alert">
              <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                  <span className="min-w-0 zrcin-break">{list.error}</span>
                  <Button size="xs" variant="outline" disabled={list.loading} onClick={reload}>重试</Button>
                </div>
              </Callout>
            </div>
          )}
          {error && (
            <div role="alert">
              <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                <span className="zrcin-break">{error}</span>
              </Callout>
            </div>
          )}
          {notice && (
            <div role="status">
              <Callout tone="success">
                <span className="zrcin-break">{notice}</span>
              </Callout>
            </div>
          )}

          {handoffs.length > 0 && (
            <div role="status">
              <Callout tone="warning" icon={<TriangleAlert className="h-4 w-4" />}>
                <div className="space-y-1">
                  <div className="font-medium">交接未完成</div>
                  {handoffs.map(row => (
                    <div key={row.engine} className="zrcin-break text-[12px] leading-5">
                      <span className="font-medium">{row.label}</span>
                      {row.at ? ` · ${row.at}` : ''}：{row.reason}
                    </div>
                  ))}
                </div>
              </Callout>
            </div>
          )}

          <Panel
            title={`规则 · ${currentKind?.label ?? ''}`.trim()}
            extra={(
              <span className="flex items-center gap-1.5">
                <span className="font-mono text-[11px] text-ink-3">{builtin.label}</span>
                {fallback && <Badge size="sm" variant="outline">库内嵌兜底</Badge>}
              </span>
            )}
            bodyClassName="p-0"
          >
            {(kinds.loading && kindList.length === 0) || (list.loading && rows.length === 0) ? (
              <div className="p-4" aria-busy="true"><SkeletonList count={5} /></div>
            ) : !list.loading && !list.error && rows.length === 0 ? (
              searching ? (
                <EmptyState
                  icon={Search}
                  title="没有匹配的规则"
                  description="换个关键词；匹配名称、id、标签和文件名。"
                  action={<Button size="sm" variant="outline" onClick={() => search('')}>清空搜索</Button>}
                />
              ) : (
                <EmptyState
                  icon={FileCode2}
                  title="这个种类还没有规则"
                  description="内置规则随节点上报；本实例的规则由你添加，执行者生成的条目在 gen/ 下。"
                  action={<Button size="sm" variant="outline" disabled={kindList.length === 0 || Boolean(currentKind?.per_call)} onClick={startNew}>新增规则</Button>}
                />
              )
            ) : null}
            {rows.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="规则列表">
                {rows.map(({ rule, key }) => {
                  const state = nodeState(rule)
                  const active = currentKey === key
                  const meta = originMeta(rule.origin)
                  return (
                    <li key={key}>
                      <div className="flex items-stretch">
                      <button
                        type="button"
                        onClick={() => { setSelected(key); setOpenDetail(key) }}
                        aria-pressed={active}
                        data-testid="rule-row"
                        data-rule-key={key}
                        className="flex min-h-[48px] w-full flex-1 items-center gap-2.5 px-3 py-2.5 text-left transition-colors hover:bg-surface-2/60 aria-pressed:bg-surface-2"
                      >
                        {rule.kind === 'fingers'
                          ? <Fingerprint className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />
                          : <FileCode2 className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />}
                        <div className="min-w-0 flex-1">
                          <div className="flex min-w-0 items-center gap-2">
                            <span className="truncate text-[13px] font-medium leading-5 text-ink">{rule.name}</span>
                            {rule.kind === 'pocs' && rule.severity && (
                              <Badge size="sm" variant={severityVariant(rule.severity)} className="shrink-0">{severityLabel(rule.severity)}</Badge>
                            )}
                            {rule.promoted && <Badge size="sm" variant="muted" className="shrink-0">已转正</Badge>}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-[11px] leading-4 text-ink-3">
                            {rule.id ? `${rule.id} · ` : ''}{rule.path ?? rule.kind}
                            {rule.lines ? ` · ${rule.lines} 条` : ''}
                          </div>
                        </div>
                        {state && <Badge size="sm" variant={RULE_BADGE[state.status]}>{state.label}</Badge>}
                        {rule.covers_builtin && <Badge size="sm" variant="warning">覆盖内置</Badge>}
                        <Badge size="sm" variant={meta.variant}>{meta.label}</Badge>
                      </button>
                      {nodeRows.length > 0 && (
                        <button
                          type="button"
                          onClick={() => setOpenNodes(openNodes === key ? '' : key)}
                          aria-expanded={openNodes === key}
                          aria-controls={openNodes === key ? 'rule-node-panel' : undefined}
                          aria-label="按节点查看规则同步状态"
                          data-testid="rule-node-toggle"
                          className="flex w-9 shrink-0 items-center justify-center text-ink-3 transition-colors hover:bg-surface-2/60 hover:text-ink"
                        >
                          <ChevronDown
                            className={'h-3.5 w-3.5 transition-transform motion-reduce:transition-none' + (openNodes === key ? '' : ' -rotate-90')}
                            aria-hidden="true"
                          />
                        </button>
                      )}
                      </div>
                      {openNodes === key && nodeRows.length > 0 && (
                        <div id="rule-node-panel" data-testid="rule-node-panel" className="border-t border-hairline bg-surface-2/40 px-3 py-2">
                          <div className="mb-1 flex flex-wrap items-center justify-between gap-2 text-[11px] text-ink-3">
                            <span>节点同步</span>
                            {nodeSummary && <span>{nodeSummary.label}</span>}
                          </div>
                          <ul className="space-y-1">
                            {nodeRows.map(row => {
                              const state = nodeSyncState(row)
                              return (
                                <li key={row.node} className="flex flex-wrap items-center gap-2 text-[11px]">
                                  <span className="font-mono text-ink-2">{row.node}</span>
                                  <Badge size="sm" variant={RULE_BADGE[state.status]}>{state.label}</Badge>
                                  {row.conflicts && row.conflicts.length > 0 && (
                                    <Badge size="sm" variant="warning">冲突 {row.conflicts.length}</Badge>
                                  )}
                                  {row.error && <span className="zrcin-break text-ink-3">{row.error}</span>}
                                  {row.digest && <span className="font-mono text-ink-3">{row.digest.slice(0, 8)}</span>}
                                </li>
                              )
                            })}
                          </ul>
                        </div>
                      )}
                    </li>
                  )
                })}
              </ul>
            )}
          </Panel>

          {matched > PAGE_SIZE && (
            <div className="flex flex-wrap items-center justify-between gap-2" role="group" aria-label="规则分页">
              <span className="zrcin-nums font-mono text-[11px] text-ink-3">第 {page} / {pageCount} 页</span>
              <div className="flex items-center gap-1.5">
                <Button size="xs" variant="outline" disabled={!hasPrev} onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}>
                  <ChevronLeft className="h-3.5 w-3.5" /> 上一页
                </Button>
                <Button size="xs" variant="outline" disabled={!hasNext} onClick={() => setOffset(offset + PAGE_SIZE)}>
                  下一页 <ChevronRight className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
          )}
        </div>

        {/* Right rail: pinned beside the scrolling rule list on wide screens, a
            full-width stacked row below xl. The page body owns the scroll, so
            sticky alone is not enough — self-start stops the grid stretching
            the rail to the list's height (a stretched sticky box has nowhere
            to stick), and the height cap lets a long rule body scroll inside
            the rail instead of pushing the import form out of the viewport.
            top-0 is measured against the scroll container's content box, which
            already sits below pageBodyPad: the resting position is exactly the
            rail's initial line, so pinning never shifts it. max-w + auto
            margin keep it flush with the page's right edge. */}
        <div className="zrcin-scroll min-w-0 w-full space-y-3 lg:sticky lg:top-0 lg:ml-auto lg:max-w-[28rem] lg:self-start lg:max-h-[calc(100dvh-7rem)] lg:overflow-y-auto">
          {draft ? (
            <Panel title={draft.path ? '编辑规则' : '新增规则'} bodyClassName="space-y-3">
              {(!draft.path && (currentKind?.identity === 'file' || currentKind?.identity === 'none')) && (
                <Field label="文件名" hint={`${currentKind.label}以文件名作身份，扩展名 ${currentKind.extensions[0]}`}>
                  <Input
                    value={draft.name}
                    onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                    className="font-mono text-[12px]"
                    placeholder="words"
                    disabled={busy}
                    aria-label="规则文件名"
                  />
                </Field>
              )}
              {!draft.path && currentKind?.category && (
                <Field label="分类" hint="规则目录下 fingers/ 的一级目录，也就是这条指纹的 tag">
                  <Input
                    value={draft.category}
                    onChange={(e) => setDraft({ ...draft, category: e.target.value })}
                    className="font-mono text-[12px]"
                    disabled={busy}
                    aria-label="指纹分类"
                  />
                </Field>
              )}
              {!draft.path && currentKind?.routes?.length ? (
                <Field label="路由" hint="子目录决定写哪个资源键">
                  <Select
                    value={draft.category || currentKind.routes[0]}
                    onValueChange={(value) => setDraft({ ...draft, category: value })}
                    disabled={busy}
                  >
                    <SelectTrigger className="h-8" aria-label="proton 路由">
                      <span>{draft.category || currentKind.routes[0]}</span>
                    </SelectTrigger>
                    <SelectContent>
                      {currentKind.routes.map(route => <SelectItem key={route} value={route}>{route}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}
              <Field label="内容" hint={currentKind?.format ?? ''}>
                <Textarea
                  value={draft.content}
                  onChange={(e) => setDraft({ ...draft, content: e.target.value })}
                  rows={18}
                  className="zrcin-break font-mono text-[12px] leading-5"
                  disabled={busy}
                  aria-label="规则内容"
                  spellCheck={false}
                />
              </Field>
              {currentKind?.layout && <p className="text-[11px] leading-4 text-ink-3">{currentKind.layout}</p>}
              <div className="flex flex-wrap items-center justify-end gap-2">
                <Button
                  size="sm"
                  data-testid="rule-save"
                  onClick={save}
                  disabled={busy || !draft.content.trim() || (!draft.path && (currentKind?.identity === 'file' || currentKind?.identity === 'none') && !draft.name.trim())}
                  aria-busy={busy}
                >
                  {busy ? <Spinner size="sm" className="h-3.5 w-3.5" /> : <SquarePen className="h-3.5 w-3.5" />}
                  {busy ? '保存中…' : '保存'}
                </Button>
                <Button size="sm" variant="outline" onClick={() => setDraft(null)} disabled={busy}>取消</Button>
              </div>
            </Panel>
          ) : current ? (
            <Panel title={current.name} extra={origin && <Badge size="sm" variant={origin.variant}>{origin.label}</Badge>} bodyClassName="space-y-3">
              {/* The whole detail body is a disclosure. First paint shows only
                  this labelled switch; picking a row opens it too. */}
              <Button
                type="button"
                size="sm"
                variant="outline"
                className="w-full justify-start"
                onClick={() => setOpenDetail(detailOpen ? '' : currentKey)}
                aria-expanded={detailOpen}
                aria-controls={detailOpen ? 'rule-detail-content' : undefined}
                title={detailOpen ? '收起详情' : '展开详情'}
                data-testid="rule-detail-toggle"
              >
                <ChevronDown
                  className={'h-3.5 w-3.5 shrink-0 text-ink-3 transition-transform motion-reduce:transition-none' + (detailOpen ? '' : ' -rotate-90')}
                  aria-hidden="true"
                />
                {detailOpen ? '收起详情' : '展开详情'}
              </Button>
              {detailOpen && (
                <div id="rule-detail-content" data-testid="rule-detail-content" className="space-y-3">
                  <div className="flex flex-wrap items-center gap-1.5">
                    {verdict && <Badge size="sm" variant={RULE_BADGE[verdict.status]}>{verdict.label}</Badge>}
                    {current.promoted && <Badge size="sm" variant="muted">已转正</Badge>}
                    {current.covers_builtin && <Badge size="sm" variant="warning">覆盖内置</Badge>}
                    {fallback && current.origin === 'builtin' && <Badge size="sm" variant="outline">库内嵌兜底</Badge>}
                    {current.kind === 'pocs' && current.severity && (
                      <Badge size="sm" variant={severityVariant(current.severity)} className="shrink-0">{severityLabel(current.severity)}</Badge>
                    )}
                    {current.protocol && <span className="font-mono text-[11px] text-ink-3">{current.protocol}</span>}
                    {current.tags?.map(tag => <Badge key={tag} size="sm" variant="outline">{tag}</Badge>)}
                  </div>
                  <div className="zrcin-break font-mono text-[11px] leading-4 text-ink-3">
                    {current.id ? `${current.id} · ` : ''}{current.path ?? current.kind}
                    {current.size ? ` · ${fmtBytes(current.size)}` : ''}
                    {current.lines ? ` · ${current.lines} 条` : ''}
                  </div>
                  {current.generated_by && (
                    <p className="text-[12px] leading-5 text-ink-2">
                      {`来源：${generatedByText(current.generated_by)}`}
                    </p>
                  )}
                  {current.reason && <p className="zrcin-break text-[12px] leading-5 text-ink-2">{current.reason}</p>}
                  {current.kind === 'pocs' && (
                    // What the scan pipeline selects this POC by. No built-in POC
                    // names a fingerprint, so this line matters most for a rule
                    // the operator has just added.
                    <p className="text-[12px] leading-5 text-ink-2">
                      {current.fingers?.length
                        ? <>对命中这些指纹的目标运行：{current.fingers.join('、')}</>
                        : '未绑定指纹，scan 不会自动选它，只有直接调用 neutron 时才跑'}
                    </p>
                  )}
                  {!contentEnabled && (
                    <p className="text-[12px] leading-5 text-ink-3">这个种类的内置内容只列名字与条数，没有正文。</p>
                  )}
                  {content.error && (
                    <div role="alert">
                      <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>{content.error}</Callout>
                    </div>
                  )}
                  {content.loading && !content.data && contentEnabled && (
                    <div className="flex items-center gap-2 text-[12px] text-ink-3">
                      <Spinner size="sm" className="h-3.5 w-3.5" />读取中
                    </div>
                  )}
                  {content.data && (
                    <pre className="zrcin-break max-h-[60vh] overflow-auto rounded-lg bg-muted px-3 py-2 font-mono text-[12px] leading-5 whitespace-pre-wrap text-ink">
                      {content.data.content}
                    </pre>
                  )}
                  <div className="flex flex-wrap items-center justify-end gap-2">
                    {/* Destructive leads the cluster: it must not sit beside the
                        primary action it can be mistaken for at speed. */}
                    {current.origin !== 'builtin' && (
                      <Button size="sm" variant="ghost" className="mr-2 text-ink-2 hover:text-destructive" disabled={busy} onClick={remove} aria-label="删除规则">
                        <Trash2 className="h-3.5 w-3.5" />删除
                      </Button>
                    )}
                    {rowKind?.per_call && (
                      <p className="mr-auto text-[12px] leading-5 text-ink-2">
                        按次使用，不进库{rowKind.per_call_hint ? `：${rowKind.per_call_hint}` : ''}
                      </p>
                    )}
                    {promotable(current) && !rowKind?.per_call && (
                      <Button size="sm" variant="outline" data-testid="promote-rule" disabled={busy} onClick={promote}>
                        <ArrowUpRight className="h-3.5 w-3.5" />转正
                      </Button>
                    )}
                    {current.origin !== 'builtin' && !rowKind?.per_call && (
                      <Button size="sm" variant="outline" disabled={busy || !content.data} onClick={startEdit}>
                        <SquarePen className="h-3.5 w-3.5" />编辑
                      </Button>
                    )}
                    {current.origin === 'builtin' && rowKind?.builtin_content && (
                      <Button size="sm" variant="outline" disabled={busy || !content.data} onClick={startCopy}>
                        <FilePlus2 className="h-3.5 w-3.5" />另存为本实例规则
                      </Button>
                    )}
                  </div>
                </div>
              )}
            </Panel>
          ) : null}

          <Panel title="上传规则" bodyClassName="space-y-3">
            <Field label="文件" hint="压缩包按顶层目录归入种类；单个文件按下方种类落库。单文件 16 MiB，压缩包 64 MiB（解压后 256 MiB）">
              <Input
                type="file"
                accept={accept || undefined}
                onChange={(e) => { setUploadFile(e.target.files?.[0] ?? null); setUploadReport(null) }}
                disabled={busy}
                aria-label="规则文件"
                className="text-[12px]"
              />
            </Field>
            <Field label="种类" hint="单个文件没有顶层目录时用它归入种类">
              <Select value={uploadKindID} onValueChange={setUploadKind} disabled={busy || kindList.length === 0}>
                <SelectTrigger className="h-8" aria-label="上传种类">
                  <span>{uploadKindSpec?.label ?? '读取种类…'}</span>
                </SelectTrigger>
                <SelectContent>
                  {kindList.map(item => (
                    <SelectItem key={item.id} value={item.id} disabled={item.per_call}>
                      {kindOptionLabel(item)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {uploadKindSpec?.category && (
              <Field label="指纹分类" hint="指纹文件落 fingers/ 下的一层目录；留空用压缩包内目录，默认 custom">
                <Input
                  value={uploadCategory}
                  onChange={(e) => setUploadCategory(e.target.value)}
                  placeholder="custom"
                  className="font-mono text-[12px]"
                  disabled={busy}
                  aria-label="上传分类"
                />
              </Field>
            )}
            {uploadKindSpec?.routes?.length ? (
              <Field label="路由" hint="子目录决定写哪个资源键">
                <Select
                  value={uploadCategory || uploadKindSpec.routes[0]}
                  onValueChange={setUploadCategory}
                  disabled={busy || kindList.length === 0}
                >
                  <SelectTrigger className="h-8" aria-label="上传路由">
                    <span>{uploadCategory || uploadKindSpec.routes[0]}</span>
                  </SelectTrigger>
                  <SelectContent>
                    {uploadKindSpec.routes.map(route => <SelectItem key={route} value={route}>{route}</SelectItem>)}
                  </SelectContent>
                </Select>
              </Field>
            ) : null}
            {uploadReport && uploadReport.files.length > 0 && (
              <ul role="list" data-testid="rule-upload-report" className="space-y-1.5" aria-label="上传结果">
                {uploadReport.files.map((f, i) => (
                  <li key={i} className="flex items-start gap-2 text-[12px] leading-5">
                    <Badge size="sm" variant={UPLOAD_BADGE[f.action]} className="shrink-0">{UPLOAD_LABEL[f.action]}</Badge>
                    <span className="min-w-0 zrcin-break">
                      <span className="font-mono text-ink-2">{f.source}</span>
                      {f.target && f.target !== f.source && <> → <span className="font-mono text-ink-3">{f.target}</span></>}
                      {f.reason && <span className="text-ink-3">（{f.reason}）</span>}
                    </span>
                  </li>
                ))}
              </ul>
            )}
            <div className="flex justify-end gap-2">
              {uploadReport && uploadReport.conflicts > 0 && uploadFile && (
                <Button size="sm" data-testid="rule-upload-overwrite" onClick={() => runUpload(true)} disabled={busy} aria-busy={busy}>
                  {busy ? '覆盖中…' : '覆盖冲突并重传'}
                </Button>
              )}
              <Button size="sm" variant="outline" data-testid="rule-upload" onClick={() => runUpload(false)} disabled={busy || !uploadFile} aria-busy={busy}>
                {busy ? <Spinner size="sm" className="h-3.5 w-3.5" /> : <Upload className="h-3.5 w-3.5" />}
                {busy ? '上传中…' : '上传'}
              </Button>
            </div>
          </Panel>

          <Panel title="按路径导入" bodyClassName="space-y-3">
            <Field label="文件或目录" hint="相对 <data> 目录，或绝对路径；目录会递归导入，顶层目录是种类的保留原位置">
              <Input
                id="rule-import-path"
                value={importPath}
                onChange={(e) => setImportPath(e.target.value)}
                placeholder="templates/neutron"
                className="font-mono text-[12px]"
                disabled={busy}
                aria-label="规则文件或目录"
              />
            </Field>
            <div className="flex justify-end">
              <Button size="sm" variant="outline" onClick={runImport} disabled={busy || !importPath.trim()} aria-busy={busy}>
                {busy ? <Spinner size="sm" className="h-3.5 w-3.5" /> : <Upload className="h-3.5 w-3.5" />}
                {busy ? '导入中…' : '导入'}
              </Button>
            </div>
          </Panel>

          <RuleSourcePanel />
        </div>
      </div>
    </Page>
  )
}
