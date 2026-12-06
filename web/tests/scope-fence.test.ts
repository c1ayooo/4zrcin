// 范围围栏的前端纯逻辑：默认表、逐字段错误映射、行 id 分配、动作配色。
// 界面只做展示与提交，判断都在这层，测试锁行为。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  emptyFenceConfig,
  emptyScopeRulesSet,
  errorMap,
  fieldError,
  nextRowID,
  actionBadgeVariant,
  saveErrorMessage,
} from '../src/lib/scope-fence.ts'
import { ApiError } from '../src/lib/api.ts'

test('the default rule table is a disabled draft with the control-plane defaults', () => {
  const set = emptyScopeRulesSet()
  assert.equal(set.enabled, false, 'a brand-new table must not judge anything')
  assert.equal(set.default_action, 'record')
  assert.equal(set.shadow, false)
  assert.deepEqual(set.rules, [])
  assert.equal(set.command?.enabled, false)
  // 命令围栏的缺省动作沿用控制面惯例：review（转人工）而不是放行。
  assert.equal(set.command?.default_action, 'review')
  assert.deepEqual(set.command?.rules, [])
})

test('the default red-line config stores empty lists with switches off', () => {
  const fence = emptyFenceConfig()
  assert.equal(fence.enabled_commands, false)
  assert.deepEqual(fence.commands, [])
  assert.equal(fence.enabled_domains, false)
  assert.deepEqual(fence.domains, [])
  assert.equal(fence.enabled_allow_domains, false)
  assert.deepEqual(fence.allow_domains, [])
})

test('field errors land on the exact row the server named', () => {
  const errors = errorMap([
    { field: 'default_action', message: 'default_action 只能是 record/review/block' },
    { field: 'rules[0].host', message: 'host 只能是 *、域名或 CIDR' },
    { field: 'command.rules[1].content', message: '正则无法编译' },
  ])
  assert.equal(fieldError(errors, 'rules[0].host'), 'host 只能是 *、域名或 CIDR')
  assert.equal(fieldError(errors, 'rules[1].host'), undefined, 'a clean row must show no error')
  assert.equal(fieldError(errors, 'command.rules[1].content'), '正则无法编译')
  assert.equal(fieldError(errors, 'default_action'), 'default_action 只能是 record/review/block')
  assert.equal(errorMap(undefined).size, 0, 'a save without field errors maps to nothing')
})

test('nextRowID never collides, even after deletions', () => {
  assert.equal(nextRowID([], 'r'), 'r1')
  assert.equal(nextRowID(['r1', 'r3'], 'r'), 'r2', 'the first free number wins')
  assert.equal(nextRowID(['r1', 'r2', 'r3'], 'r'), 'r4')
  // 手改过的 id（如 in-range）不参与编号，但编号必须绕开它们。
  assert.equal(nextRowID(['r1', 'in-range'], 'r'), 'r2')
})

test('actions read as their severity, unknown actions fall back to outline', () => {
  assert.equal(actionBadgeVariant('record'), 'info')
  assert.equal(actionBadgeVariant('review'), 'warning')
  assert.equal(actionBadgeVariant('block'), 'danger')
  assert.equal(actionBadgeVariant('deny'), 'danger')
  assert.equal(actionBadgeVariant('nonsense'), 'outline')
})

test('a refused save names the first field, a conflict says refresh', () => {
  const field = saveErrorMessage(new ApiError(400, '范围规则未保存', undefined, {
    errors: [{ field: 'rules[0].host', message: 'host 不能为空' }],
  }))
  assert.match(field, /rules\[0\]\.host/)
  assert.match(field, /host 不能为空/)
  assert.match(saveErrorMessage(new ApiError(409, '已被改过', 'document_conflict')), /刷新/)
  assert.match(saveErrorMessage(new ApiError(403, 'forbidden')), /操作员/)
  assert.equal(saveErrorMessage(new Error('网络断了')), '网络断了')
})
