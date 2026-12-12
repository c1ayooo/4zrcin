import { useEffect, useState } from 'react'
import { Check, Copy, Eye, EyeOff, Loader2, RefreshCw, Shuffle } from 'lucide-react'
import {
  Button, Callout, Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle,
  Field, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, ToggleGroup, ToggleGroupItem,
} from '@cyber/ui'
import { api } from '@/lib/api'
import type { ExecutorAccess, ExecutorArch, ExecutorInput, ExecutorOS, ExecutorRunMode, ExecutorSpec, ExecutorTunnel } from '@/lib/types'

/**
 * 添加执行器（原型第 5 张）：填 ID、选 OS/架构/运行方式、跳过 TLS、代理，
 * 选择「命令接入」或「SSH 接入」。命令接入回一段可复制脚本；SSH 接入额外填
 * 主机/端口/账号/密码或私钥，登记后由后端 SSH 拨号一键部署。命令预览走后端
 * preview 端点，保证弹窗里看到的和实际部署的是同一条命令。
 */

const OS_OPTIONS: { value: ExecutorOS; label: string }[] = [
  { value: 'linux', label: 'Linux' },
  { value: 'windows', label: 'Windows' },
  { value: 'macos', label: 'macOS' },
]
const ARCH_OPTIONS: { value: ExecutorArch; label: string }[] = [
  { value: 'x86_64', label: 'x86_64' },
  { value: 'arm64', label: 'ARM64' },
]
const RUN_OPTIONS: { value: ExecutorRunMode; label: string }[] = [
  { value: 'background', label: '后台运行' },
  { value: 'foreground', label: '前台运行' },
]

function randomID(): string {
  const bytes = new Uint8Array(12)
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) crypto.getRandomValues(bytes)
  else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256)
  return 'exec_' + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

export function AddExecutorDialog({ open, onOpenChange, onCreated }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (spec: ExecutorSpec) => void
}) {
  const [id, setID] = useState(randomID)
  const [name, setName] = useState('')
  const [os, setOS] = useState<ExecutorOS>('linux')
  const [arch, setArch] = useState<ExecutorArch>('x86_64')
  const [runMode, setRunMode] = useState<ExecutorRunMode>('background')
  const [proxy, setProxy] = useState('')
  const [access, setAccess] = useState<ExecutorAccess>('command')
  const [host, setHost] = useState('')
  const [port, setPort] = useState('22')
  const [username, setUsername] = useState('root')
  const [authMode, setAuthMode] = useState<'password' | 'key'>('password')
  const [password, setPassword] = useState('')
  const [privateKey, setPrivateKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [reveal, setReveal] = useState(false)
  const [preview, setPreview] = useState('')
  const [tunnel, setTunnel] = useState<ExecutorTunnel>('direct')
  const [previewError, setPreviewError] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [copied, setCopied] = useState(false)

  // 命令预览随 OS/架构/运行方式变化重新拉取；SSH 接入同样给命令（部署时会是同一条）。
  useEffect(() => {
    if (!open) return
    let alive = true
    setPreviewError('')
    api.previewExecutorCommand({ id, os, arch, run_mode: runMode })
      .then((r) => { if (alive) { setPreview(r.command); setTunnel(r.tunnel) } })
      .catch((e) => { if (alive) { setPreview(''); setPreviewError(e instanceof Error ? e.message : String(e)) } })
    return () => { alive = false }
  }, [open, id, os, arch, runMode])

  function reset() {
    setID(randomID()); setName(''); setOS('linux'); setArch('x86_64'); setRunMode('background')
    setProxy(''); setAccess('command'); setHost(''); setPort('22'); setUsername('root')
    setAuthMode('password'); setPassword(''); setPrivateKey(''); setPassphrase(''); setError(''); setPreview('')
  }

  async function submit() {
    setError('')
    const input: ExecutorInput = {
      id: id.trim(), name: name.trim() || undefined, os, arch, run_mode: runMode,
      access, proxy: proxy.trim() || undefined,
      ...(access === 'ssh'
        ? {
            host: host.trim(), port: Number(port) || 22, username: username.trim(),
            password: authMode === 'password' ? password : undefined,
            private_key: authMode === 'key' ? privateKey : undefined,
            passphrase: authMode === 'key' && passphrase ? passphrase : undefined,
          }
        : {}),
    }
    setBusy(true)
    try {
      const res = await api.createExecutor(input)
      onCreated(res.executor)
      reset()
      onOpenChange(false)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function copyPreview() {
    try { await navigator.clipboard.writeText(preview); setCopied(true); setTimeout(() => setCopied(false), 1500) } catch { /* 剪贴板不可用时忽略 */ }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-h-[90dvh] max-w-[calc(100%-2rem)] grid-cols-[minmax(0,1fr)] overflow-y-auto overscroll-contain sm:max-w-2xl" aria-busy={busy}>
        <DialogHeader>
          <DialogTitle>添加执行器</DialogTitle>
          <DialogDescription>登记一台远程机器，SSH 一键上传 scan 程序并接入 Hub；Hub 配置了 4zrouter 中继时，执行器经中继连回来。</DialogDescription>
        </DialogHeader>

        {/* min-w-0：部署命令是一行超长文本，不约束时会把 Dialog 的网格轨道撑到命令宽度。 */}
        <div className="min-w-0 space-y-4">
          <Field label="执行器 ID" hint="唯一标识，重连复用；可随机生成">
            <div className="flex gap-2">
              <Input value={id} onChange={(e) => setID(e.target.value)} className="min-w-0 flex-1 font-mono text-caption" spellCheck={false} autoComplete="off" />
              <Button type="button" size="sm" variant="outline" onClick={() => setID(randomID())}><Shuffle className="h-3.5 w-3.5" /> 随机生成</Button>
            </div>
          </Field>

          <Field label="名称" hint="可选，便于在列表里辨认">
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="例如 内网跳板机" className="h-8" />
          </Field>

          <Field label="目标机器的操作系统">
            <ToggleGroup value={os} onValueChange={(v) => setOS(v as ExecutorOS)} ariaLabel="操作系统" className="w-full">
              {OS_OPTIONS.map((o) => <ToggleGroupItem key={o.value} value={o.value} className="flex-1">{o.label}</ToggleGroupItem>)}
            </ToggleGroup>
          </Field>

          <Field label="处理器架构">
            <ToggleGroup value={arch} onValueChange={(v) => setArch(v as ExecutorArch)} ariaLabel="架构" className="w-full">
              {ARCH_OPTIONS.map((a) => <ToggleGroupItem key={a.value} value={a.value} className="flex-1">{a.label}</ToggleGroupItem>)}
            </ToggleGroup>
          </Field>

          <Field label="运行方式" hint="后台运行会写日志文件并 detach">
            <ToggleGroup value={runMode} onValueChange={(v) => setRunMode(v as ExecutorRunMode)} ariaLabel="运行方式" className="w-full">
              {RUN_OPTIONS.map((r) => <ToggleGroupItem key={r.value} value={r.value} className="flex-1">{r.label}</ToggleGroupItem>)}
            </ToggleGroup>
          </Field>

          <Field label="代理" hint="可选，HTTPS_PROXY/HTTP_PROXY；目标机访问中继需要出网代理时填">
            <Input value={proxy} onChange={(e) => setProxy(e.target.value)} placeholder="http://10.0.0.1:8080" className="h-8 font-mono text-caption" spellCheck={false} autoComplete="off" />
          </Field>

          <Field label="接入方式">
            <ToggleGroup value={access} onValueChange={(v) => setAccess(v as ExecutorAccess)} ariaLabel="接入方式" className="w-full">
              <ToggleGroupItem value="command" className="flex-1">命令接入</ToggleGroupItem>
              <ToggleGroupItem value="ssh" className="flex-1">SSH 接入</ToggleGroupItem>
            </ToggleGroup>
          </Field>

          {access === 'ssh' && (
            <div className="space-y-3 rounded-lg border border-hairline bg-surface-2/30 p-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_120px]">
                <Field label="主机"><Input value={host} onChange={(e) => setHost(e.target.value)} placeholder="10.0.0.5" className="h-8 font-mono text-caption" spellCheck={false} autoComplete="off" /></Field>
                <Field label="端口"><Input value={port} onChange={(e) => setPort(e.target.value.replace(/[^0-9]/g, ''))} className="h-8 font-mono text-caption" inputMode="numeric" /></Field>
              </div>
              <Field label="用户名"><Input value={username} onChange={(e) => setUsername(e.target.value)} className="h-8 font-mono text-caption" spellCheck={false} autoComplete="off" /></Field>
              <Field label="认证方式">
                <ToggleGroup value={authMode} onValueChange={(v) => setAuthMode(v as 'password' | 'key')} ariaLabel="认证方式" className="w-full">
                  <ToggleGroupItem value="password" className="flex-1">账号密码</ToggleGroupItem>
                  <ToggleGroupItem value="key" className="flex-1">私钥</ToggleGroupItem>
                </ToggleGroup>
              </Field>
              {authMode === 'password' ? (
                <Field label="密码">
                  <div className="flex gap-2">
                    <Input type={reveal ? 'text' : 'password'} value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" className="min-w-0 flex-1 font-mono text-caption" />
                    <Button type="button" size="icon-sm" variant="ghost" aria-label={reveal ? '隐藏密码' : '显示密码'} onClick={() => setReveal((v) => !v)}>
                      {reveal ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                    </Button>
                  </div>
                </Field>
              ) : (
                <>
                  <Field label="私钥" hint="PEM 私钥全文">
                    <textarea value={privateKey} onChange={(e) => setPrivateKey(e.target.value)} rows={5} spellCheck={false} className="zrcin-break w-full rounded-lg border border-hairline bg-surface-1 p-2 font-mono text-caption text-ink" />
                  </Field>
                  <Field label="私钥口令" hint="可选">
                    <Input type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} className="h-8 font-mono text-caption" autoComplete="new-password" />
                  </Field>
                </>
              )}
            </div>
          )}

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-caption font-medium text-ink-2">一键接入命令</span>
              <Button type="button" size="xs" variant="ghost" onClick={() => void copyPreview()} disabled={!preview}>
                {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />} {copied ? '已复制' : '复制'}
              </Button>
            </div>
            {previewError ? (
              <Callout tone="warning">{previewError}</Callout>
            ) : (
              <pre className="zrcin-scroll zrcin-break max-h-40 overflow-auto rounded-lg border border-hairline bg-background p-3 font-mono text-meta leading-relaxed text-ink-2">{preview || <Loader2 className="h-3.5 w-3.5 motion-safe:animate-spin" />}</pre>
            )}
            <p className="text-meta text-ink-3">
              {access === 'ssh'
                ? '登记后会通过 SSH 上传 scan 程序（约 200MB）并启动，命令跑完会检查进程是否活着。'
                : '复制到目标机执行；执行器会在接入 Hub 后自动变为在线。'}
              {tunnel === 'relay'
                ? 'Hub 已配置 4zrouter 中继，执行器经中继连回来。'
                : '当前没有配置中继：命令里的 Hub 地址是本机环回，只能部署到控制面本机。'}
            </p>
          </div>

          {error && <Callout tone="destructive">{error}</Callout>}
        </div>

        <div className="mt-4 flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={busy}>取消</Button>
          <Button type="button" onClick={() => void submit()} loading={busy} loadingLabel="登记中…">登记执行器</Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
