// The composer under the operator's conversation with the commander.
//
// A message here is one directive to the commander, and the text is exactly
// what the commander reads: an "@in_…" names an intent it should look at, and
// every uploaded file is one line carrying its name and the path the commander
// reads it by. There is no hidden field and no receipt paragraph — the sent
// row in the thread shows where the message stands.
import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { ArrowUp, AtSign, Paperclip, X } from 'lucide-react'
import { Button, Textarea } from '@cyber/ui'
import { api } from '@/lib/api'
import { useSessionState } from '@/lib/session-state'
import { composeMessage, insertMention, mentionQuery } from '@/lib/commander-conversation'
import {
  directiveErrorMessage,
  directiveFingerprint,
  directiveKeyFor,
  directiveRequest,
  oneShotDirections,
  randomRequestKey,
  type DirectiveDraft,
} from '@/lib/directive'
import { usePoll } from '@/lib/hooks'
import { fmtBytes } from '@/lib/format'
import type { OperatorFile } from '@/lib/types'

/** The server's limit for one directive, attachments included. */
const MAX_RUNES = 4000
const MAX_FILES = 5

interface Attachment {
  key: string
  name: string
  size: number
  /** Set once the upload landed; until then the message cannot be sent. */
  file?: OperatorFile
  error?: string
}

export function CommanderComposer({ onSent }: { onSent?: () => void }) {
  const [text, setText] = useSessionState('composer.commander.text', '')
  const [savedKey, setSavedKey] = useSessionState('composer.commander.request', { fingerprint: '', key: '' })
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [caret, setCaret] = useState(0)
  const [pickerOpen, setPickerOpen] = useState(true)
  const [highlight, setHighlight] = useState(0)
  const textarea = useRef<HTMLTextAreaElement>(null)
  const picker = useRef<HTMLInputElement>(null)
  const keyRef = useRef(savedKey)
  // The mention list reads the same directions the 下发 box lists.
  const intents = usePoll(api.intents, 8000)
  const directions = useMemo(() => oneShotDirections(intents.data ?? []), [intents.data])

  const active = pickerOpen ? mentionQuery(text, caret) : null
  const matches = useMemo(() => {
    if (!active) return []
    const query = active.query.toLowerCase()
    return directions
      .filter((intent) => !query || intent.id.toLowerCase().includes(query) || intent.title.toLowerCase().includes(query))
      .slice(0, 6)
  }, [active?.query, directions])

  // The field grows with the draft up to a cap; past it, it scrolls.
  useEffect(() => {
    const el = textarea.current
    if (!el) return
    el.style.height = '0px'
    el.style.height = `${Math.min(el.scrollHeight, 240)}px`
  }, [text])

  useEffect(() => setHighlight(0), [active?.query])

  function pick(id: string) {
    const next = insertMention(text, caret, id)
    setText(next.text)
    setPickerOpen(false)
    requestAnimationFrame(() => {
      textarea.current?.focus()
      textarea.current?.setSelectionRange(next.caret, next.caret)
    })
  }

  function upload(list: FileList | null) {
    if (!list) return
    setError('')
    for (const file of Array.from(list).slice(0, Math.max(0, MAX_FILES - attachments.length))) {
      const key = `${file.name}:${file.size}:${Date.now()}:${Math.random()}`
      setAttachments((current) => [...current, { key, name: file.name, size: file.size }])
      void api
        .uploadFile(file)
        .then((uploaded) => setAttachments((current) => current.map((a) => (a.key === key ? { ...a, file: uploaded } : a))))
        .catch((e: unknown) =>
          setAttachments((current) => current.map((a) => (a.key === key ? { ...a, error: directiveErrorMessage(e) } : a))),
        )
    }
    if (picker.current) picker.current.value = ''
  }

  function remove(key: string) {
    const target = attachments.find((a) => a.key === key)
    // A file the message never used is not left behind on the server.
    if (target?.file) void api.deleteFile(target.file.id).catch(() => undefined)
    setAttachments((current) => current.filter((a) => a.key !== key))
  }

  async function send() {
    const files = (attachments.filter((a) => a.file) as { file: OperatorFile }[]).map((a) => a.file)
    const content = composeMessage(text, files)
    if (!content || busy || attachments.some((a) => !a.file && !a.error)) return
    if (content.length > MAX_RUNES) {
      setError(`正文加附件共 ${content.length} 字，超过 ${MAX_RUNES} 字`)
      return
    }
    const draft: DirectiveDraft = { text: content, target: 'commander', intentID: '' }
    keyRef.current = directiveKeyFor(keyRef.current, directiveFingerprint(draft), randomRequestKey)
    setSavedKey(keyRef.current)
    setBusy(true)
    setError('')
    try {
      await api.directive(directiveRequest(draft, keyRef.current.key))
      // Only a successful server answer clears the draft: never optimistic.
      setText('')
      setAttachments([])
      keyRef.current = { fingerprint: '', key: '' }
      setSavedKey(keyRef.current)
      onSent?.()
    } catch (e) {
      setError(directiveErrorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  function onKeyDown(e: ReactKeyboardEvent<HTMLTextAreaElement>) {
    // Safari dispatches the confirming Enter before `compositionend`, so
    // `isComposing` alone is not enough: keyCode 229 is the IME marker.
    const native = e.nativeEvent
    const composing = native.isComposing || native.keyCode === 229
    if (matches.length > 0 && !composing) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        setHighlight((index) => (index + (e.key === 'ArrowDown' ? 1 : matches.length - 1)) % matches.length)
        return
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault()
        pick(matches[highlight].id)
        return
      }
      if (e.key === 'Escape') {
        setPickerOpen(false)
        return
      }
    }
    if (e.key === 'Enter' && !e.shiftKey && !composing) {
      e.preventDefault()
      void send()
    }
  }

  const uploading = attachments.some((a) => !a.file && !a.error)
  const canSend = (Boolean(text.trim()) || attachments.some((a) => a.file)) && !uploading
  const left = MAX_RUNES - text.length

  return (
    <div className="shrink-0 border-t border-hairline p-3" data-commander-composer>
      {attachments.length > 0 && (
        <ul aria-label="附件" className="mb-2 flex flex-wrap gap-1">
          {attachments.map((a) => (
            <li
              key={a.key}
              className={`flex max-w-full items-center gap-1 rounded-md border px-2 py-1 text-meta ${a.error ? 'border-destructive/40 text-destructive' : 'border-border text-ink-2'}`}
            >
              <Paperclip className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="zrcin-break min-w-0">{a.name}</span>
              {a.error ? (
                <span className="zrcin-break min-w-0 flex-none">{a.error}</span>
              ) : (
                <span className="zrcin-nums flex-none text-ink-3">{a.file ? fmtBytes(a.size) : '上传中…'}</span>
              )}
              <button
                type="button"
                onClick={() => remove(a.key)}
                disabled={busy}
                aria-label={`移除 ${a.name}`}
                className="flex-none rounded p-0.5 text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink-1"
              >
                <X className="size-3" aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="relative">
        {matches.length > 0 && (
          <div
            role="listbox"
            aria-label="引用意图"
            className="absolute bottom-full left-0 z-10 mb-2 w-full max-w-sm overflow-hidden rounded-lg border border-border bg-card p-1 shadow-elevated"
          >
            {matches.map((intent, index) => (
              <button
                key={intent.id}
                type="button"
                role="option"
                aria-selected={index === highlight}
                onClick={() => pick(intent.id)}
                className={`flex w-full items-baseline gap-2 rounded-md px-2 py-1.5 text-left text-ui transition-colors ${index === highlight ? 'bg-surface-3' : 'hover:bg-surface-2'}`}
              >
                <span className="flex-none font-mono text-meta text-primary">{`@${intent.id}`}</span>
                <span className="min-w-0 flex-1 truncate text-ink-2">{intent.title}</span>
              </button>
            ))}
          </div>
        )}
        <Textarea
          ref={textarea}
          rows={1}
          value={text}
          disabled={busy}
          onChange={(e) => {
            setText(e.target.value)
            setCaret(e.target.selectionStart ?? e.target.value.length)
            setPickerOpen(true)
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? caret)}
          onKeyDown={onKeyDown}
          maxLength={MAX_RUNES}
          enterKeyHint="send"
          aria-label="给指挥官的消息"
          placeholder="给指挥官发消息，@ 引用意图"
          className="min-h-[44px] resize-none text-ui leading-relaxed placeholder:text-ink-2"
        />
      </div>
      <div className="mt-2 flex items-center gap-1">
        <input ref={picker} type="file" multiple className="hidden" onChange={(e) => upload(e.target.files)} />
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="上传文件"
          title="上传文件"
          disabled={busy || attachments.length >= MAX_FILES}
          onClick={() => picker.current?.click()}
        >
          <Paperclip className="size-4" aria-hidden="true" />
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="引用意图"
          title="引用意图"
          disabled={busy || directions.length === 0}
          onClick={() => {
            // A new "@" at the end of the draft opens the list for it.
            const next = `${text}${text && !/\s$/.test(text) ? ' ' : ''}@`
            setText(next)
            setCaret(next.length)
            setPickerOpen(true)
            requestAnimationFrame(() => textarea.current?.focus())
          }}
        >
          <AtSign className="size-4" aria-hidden="true" />
        </Button>
        <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{left <= 400 ? `${left}` : ''}</span>
        <Button
          size="icon-sm"
          aria-label="发送"
          title="发送"
          className="ml-1"
          disabled={!canSend}
          onClick={() => void send()}
          loading={busy}
          loadingLabel="发送中"
        >
          <ArrowUp className="size-4" aria-hidden="true" />
        </Button>
      </div>
      {error && (
        <p role="alert" className="mt-2 text-meta leading-4 text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}
