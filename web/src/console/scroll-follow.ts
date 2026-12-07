// The scroll container's pin decision for the runs page, as a pure function
// so the failure modes have reproduction tests (tests/scroll-follow.test.ts).
//
// The rules are ordered, and each one is there because of a measured failure:
//
// - The bottom band is judged FIRST: within 80px of the bottom the view is
//   pinned, whatever direction the event moved. The content SHRINKS while a
//   run is going (conclusion text, live status bar, subagent card all change
//   length), and with the view glued to the bottom the browser clamps
//   scrollTop back — measured scrollTop 254 → 218 with scrollHeight
//   924 → 888, distance-from-bottom 0 both times. Judging an upward scroll
//   before the band read that clamp as the operator scrolling away and the
//   follow silently stopped within 6 seconds — with the view still at the
//   bottom, 「回到最新」 never appeared to reveal it.
// - Above the band, unpinning needs BOTH a moved position AND a view that
//   ended farther from the bottom than the last sample; either condition
//   alone has a measured counterexample:
//   · 「scrollTop got smaller」 alone misses the fact-row jump: the step
//     expands first (690px more content) before scrolling to the row, so
//     scrollTop 624 → 845 — a LARGER number — while distance went 0 →
//     469px. Not unpinning there let the next event drag the view back.
//   · 「distance grew」 alone reads the follow's own echo as an operator
//     scroll: startup replay arrives in bursts, so a late follow scroll can
//     dispatch after the content grew again — scrollTop 170 unchanged,
//     scrollHeight 840 → 924, distance 84px. That is ours, not the
//     operator's.
//   · Overwriting the pin state with 「near bottom or not」 on every event
//     (the original write) cancels the pin the moment the follow's own
//     scroll lands right after the content grew again — position moved,
//     distance past the band but NOT farther than before; measured on a
//     replaying run, over 16s the view trailed 771px growing to 1507px and
//     never followed again.
// - Every other event leaves the pin state alone.
//
// The first scroll event after a session switch has no previous sample
// (`prev === null`): only the bottom-band rule can change the state, so a
// position jump caused by the switch itself never reads as a scroll-away.

/** 上一次滚动事件的采样：判定要拿上一次的离底距离（scrollHeight −
 *  scrollTop − clientHeight）和这次的比，三个字段都得记。 */
export interface ScrollSample {
  scrollTop: number
  scrollHeight: number
  clientHeight: number
}

/** 贴底带：离底不到它算贴底（保持/恢复吸底；「回到最新」不出现）。 */
export const NEAR_BOTTOM_PX = 80

/** 这次滚动位置离底部多远（像素）。 */
export const fromBottom = (pos: ScrollSample): number =>
  pos.scrollHeight - pos.scrollTop - pos.clientHeight

/** 吸底判定：输入当前是否吸底、上一次与这一次的滚动采样，输出是否吸底。
 *  顺序：贴底带内吸底，不论方向；贴底带外位置变了且离底比上一次远才取消；
 *  其余不动。「回到最新」的可见条件由此派生——已取消吸底（只可能是这条
 *  取消规则达成的）且离底不小于贴底带。 */
export const nextPinned = (pinned: boolean, prev: ScrollSample | null, pos: ScrollSample): boolean => {
  if (fromBottom(pos) < NEAR_BOTTOM_PX) return true
  if (prev !== null && pos.scrollTop !== prev.scrollTop && fromBottom(pos) > fromBottom(prev)) return false
  return pinned
}
