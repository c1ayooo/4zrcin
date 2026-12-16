// commander_round 帧的解析（会话页轮次开始推送的前端半边）。
//
// 失败场景（2026-12-15 实测）：指挥官轮次 50–350 秒，前端错过开始就只能等
// 5 秒 runs 轮询才显示「思考中」并连事件流。run 行落账即推一帧 commander_round
// （run id + purpose），解析层必须把好帧交出去、坏帧当没有这帧（轮询兜底仍在，
// 不能因一帧坏数据打断快照流）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parseCommanderRoundFrame } from '../src/lib/commander-round-frame.ts'

test('好帧交出 run id 与 purpose', () => {
  assert.deepEqual(parseCommanderRoundFrame('{"run_id":"run_abc","purpose":"commander"}'), {
    run_id: 'run_abc',
    purpose: 'commander',
  })
})

test('缺 run id 的帧当没有这帧', () => {
  assert.equal(parseCommanderRoundFrame('{"purpose":"commander"}'), null)
  assert.equal(parseCommanderRoundFrame('{"run_id":"  ","purpose":"commander"}'), null)
})

test('坏 JSON 当没有这帧，不抛错', () => {
  assert.equal(parseCommanderRoundFrame('not-json'), null)
})
