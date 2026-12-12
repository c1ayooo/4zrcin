// 执行器接入路径的落账与提示（2026-12-12 实测修订）。
// 失败原因：未配置中继时，接入命令里的 Hub 地址是本机环回，目标机连不回来；
// 而界面固定写着「经 4zrouter 连接」，操作员会按错误的前提排查。后端在
// deploy/preview 响应里回 tunnel，前端必须按它说明「经中继」还是「只能本机」。
// 边界：只锁字段透传与两种模式的文案分支，不锁具体句式。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const api = readFileSync(new URL('../src/lib/api.ts', import.meta.url), 'utf8')
const dialog = readFileSync(new URL('../src/components/AddExecutorDialog.tsx', import.meta.url), 'utf8')
const page = readFileSync(new URL('../src/views/Executors.tsx', import.meta.url), 'utf8')

test('部署与预览的返回类型带 tunnel', () => {
  assert.match(api, /deployExecutor:[\s\S]*?tunnel: ExecutorTunnel/)
  assert.match(api, /previewExecutorCommand:[\s\S]*?ExecutorTunnel/)
})

test('弹窗按预览返回的 tunnel 说明中继与本机限制', () => {
  assert.match(dialog, /setTunnel\(r\.tunnel\)/)
  assert.match(dialog, /tunnel === 'relay'[\s\S]*?经中继/)
  assert.match(dialog, /只能部署到控制面本机/)
})

test('SSH 部署说明会先上传 scan 程序', () => {
  assert.match(dialog, /上传 scan 程序（约 200MB）/)
})

test('部署结果提示区分中继与无中继', () => {
  assert.match(page, /res\.tunnel === 'relay'/)
  assert.match(page, /远端目标连不回来/)
})
