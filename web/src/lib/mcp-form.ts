import type { MCPServerConfig } from './types.ts'
import { parseMCPServersDraft } from './settings.ts'

/**
 * MCP 服务器的表单模型：一行一个服务器，行内字段与 harness 的
 * tools/mcp.ServerConfig 一一对应。
 *
 * 表单只做形状转换与逐行提示，最终仍交给 `parseMCPServersDraft` 校验——别名
 * 规则、command/url 互斥、URL 形状、超时、白名单去重都只有那一份实现，服务端
 * 仍是最终权威。`***` 是读回的已保存密钥占位，原样回写时服务端会与存储值合并，
 * 这里不解释也不清空它。
 */

export type McpEndpointMode = 'command' | 'url'
export type McpToolsMode = 'all' | 'only'

export interface McpFormRow {
  /** React key；不参与提交。 */
  key: string
  alias: string
  mode: McpEndpointMode
  command: string
  args: string
  cwd: string
  url: string
  env: string
  headers: string
  toolsMode: McpToolsMode
  tools: string
  startupTimeout: string
  timeout: string
}

export type McpFormField = 'alias' | 'command' | 'url' | 'env' | 'headers' | 'tools' | 'startupTimeout' | 'timeout'

export interface McpFormProblem {
  rowKey: string
  field?: McpFormField
  message: string
}

export interface McpFormBuild {
  /** 要 PUT 的对象，或表单无效时的 null。 */
  value: Record<string, MCPServerConfig> | null
  /** 无法归到某一行的错误（服务端同款规则在这里报出）。 */
  error?: string
  /** 能归到某一行的错误：只在该行内显示，不重复到页级。 */
  problem?: McpFormProblem
  /** 未知字段被丢弃等非阻断提示。 */
  warnings: string[]
}

function splitLines(text: string): string[] {
  return text.split(/\r?\n/).map((line) => line.trim()).filter(Boolean)
}

function linesText(value?: string[] | null): string {
  return (value ?? []).join('\n')
}

function pairsText(value?: Record<string, string>): string {
  return Object.entries(value ?? {}).map(([key, entry]) => `${key}=${entry}`).join('\n')
}

/** 已保存的注册表 → 表单行；顺序沿用读回的对象顺序。 */
export function mcpFormRows(servers?: Record<string, MCPServerConfig> | null): McpFormRow[] {
  return Object.entries(servers ?? {}).map(([alias, server], index) => ({
    key: `srv-${index}`,
    alias,
    mode: server.command ? 'command' : 'url',
    command: server.command ?? '',
    args: linesText(server.args),
    cwd: server.cwd ?? '',
    url: server.url ?? '',
    env: pairsText(server.env),
    headers: pairsText(server.headers),
    // 读回的工具列表：nil 表示挂载全部，[] 表示一个也不挂载；两种状态不能在
    // 表单里坍缩成同一种空文本，否则一次保存就会悄悄放宽白名单。
    toolsMode: Array.isArray(server.tools) ? 'only' : 'all',
    tools: linesText(server.tools),
    startupTimeout: server.startupTimeoutSeconds == null ? '' : String(server.startupTimeoutSeconds),
    timeout: server.timeoutSeconds == null ? '' : String(server.timeoutSeconds),
  }))
}

/** 新增一行空白服务器。 */
export function blankMcpRow(key: string): McpFormRow {
  return {
    key,
    alias: '',
    mode: 'command',
    command: '',
    args: '',
    cwd: '',
    url: '',
    env: '',
    headers: '',
    toolsMode: 'all',
    tools: '',
    startupTimeout: '',
    timeout: '',
  }
}

function blankRow(row: McpFormRow): boolean {
  return !row.alias.trim()
    && !row.command.trim()
    && !row.args.trim()
    && !row.cwd.trim()
    && !row.url.trim()
    && !row.env.trim()
    && !row.headers.trim()
    && !row.tools.trim()
    && !row.startupTimeout.trim()
    && !row.timeout.trim()
    && row.toolsMode === 'all'
}

function pairs(text: string, label: string): { value: Record<string, string> } | { error: string } {
  const out: Record<string, string> = {}
  for (const line of splitLines(text)) {
    const at = line.indexOf('=')
    if (at <= 0) return { error: `${label}「${line}」不是 KEY=VALUE` }
    const key = line.slice(0, at).trim()
    if (!key) return { error: `${label}「${line}」缺少键` }
    out[key] = line.slice(at + 1).trim()
  }
  return { value: out }
}

/**
 * 表单行 → PUT 对象。空行（新加未填）跳过；别名缺失/重复、命令或 URL 缺失、
 * KEY=VALUE 行写坏、超时不是非负整数都归到出错的那一行。最后再走一次
 * `parseMCPServersDraft`，保证与 JSON 编辑器和后端是同一条规则。
 */
export function buildMcpServers(rows: McpFormRow[]): McpFormBuild {
  const warnings: string[] = []
  const servers: Record<string, MCPServerConfig> = {}
  for (const row of rows) {
    const alias = row.alias.trim()
    if (!alias) {
      if (blankRow(row)) continue
      return { value: null, problem: { rowKey: row.key, field: 'alias', message: '填写服务器别名' }, warnings }
    }
    if (servers[alias]) {
      return { value: null, problem: { rowKey: row.key, field: 'alias', message: `别名「${alias}」重复` }, warnings }
    }
    const server: MCPServerConfig = {}
    if (row.mode === 'command') {
      const command = row.command.trim()
      if (!command) return { value: null, problem: { rowKey: row.key, field: 'command', message: '填写要启动的命令' }, warnings }
      server.command = command
      const args = splitLines(row.args)
      if (args.length > 0) server.args = args
      const cwd = row.cwd.trim()
      if (cwd) server.cwd = cwd
      const env = pairs(row.env, '环境变量')
      if ('error' in env) return { value: null, problem: { rowKey: row.key, field: 'env', message: env.error }, warnings }
      if (Object.keys(env.value).length > 0) server.env = env.value
    } else {
      const url = row.url.trim()
      if (!url) return { value: null, problem: { rowKey: row.key, field: 'url', message: '填写服务地址' }, warnings }
      server.url = url
      const headers = pairs(row.headers, '请求头')
      if ('error' in headers) return { value: null, problem: { rowKey: row.key, field: 'headers', message: headers.error }, warnings }
      if (Object.keys(headers.value).length > 0) server.headers = headers.value
    }
    if (row.toolsMode === 'only') server.tools = splitLines(row.tools)
    const timeouts: [keyof Pick<MCPServerConfig, 'startupTimeoutSeconds' | 'timeoutSeconds'>, McpFormField, string, string][] = [
      ['startupTimeoutSeconds', 'startupTimeout', row.startupTimeout, '启动超时'],
      ['timeoutSeconds', 'timeout', row.timeout, '调用超时'],
    ]
    for (const [key, field, raw, label] of timeouts) {
      const text = raw.trim()
      if (!text) continue
      if (!/^\d+$/.test(text) || !Number.isSafeInteger(Number(text))) {
        return { value: null, problem: { rowKey: row.key, field, message: `${label}必须是非负整数秒` }, warnings }
      }
      server[key] = Number(text)
    }
    servers[alias] = server
  }
  if (Object.keys(servers).length === 0) return { value: {}, warnings }
  const parsed = parseMCPServersDraft(JSON.stringify(servers))
  if (!parsed.value) return { value: null, error: parsed.error, warnings: [...warnings, ...parsed.warnings] }
  return { value: parsed.value, warnings: [...warnings, ...parsed.warnings] }
}

/** 分享用的配置片段：与面板提交的 mcpServers 对象同形，可直接粘贴复用。 */
export function mcpShareJSON(value: Record<string, MCPServerConfig>): string {
  return JSON.stringify(value, null, 2)
}
