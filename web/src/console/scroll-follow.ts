// The scroll container's pin decision for the runs page, as a pure function
// so the failure modes have reproduction tests (tests/scroll-follow.test.ts).
//
// While a run is going, the pinned follow races the content growth: the
// scroll event triggered by the follow itself can land at the moment the
// content has grown again, with the view still far from the bottom. Deciding
// 「吸底 = 离底不到 80px」 on every scroll event reads that moment as the
// operator scrolling away and cancels the follow mid-run — measured on a
// replaying run: over 16s the view trailed 771px growing to 1507px and never
// followed again.
//
// The content also SHRINKS while a run is going: the conclusion text, the
// live status bar and the subagent card all change length. With the view
// glued to the bottom, the browser clamps scrollTop back — which reads as
// "scrollTop got smaller". Judging an upward scroll before the bottom band
// unpinning there too: measured, scrollTop 254 → 218 with scrollHeight
// 924 → 888, distance-from-bottom 0 both times, the follow silently stopped
// within 6 seconds — and with the view still at the bottom, 「回到最新」
// never appeared to reveal it.
//
// So the rules, in order:
// - within the bottom band (from-bottom < 80px): pinned, whatever direction
//   the event moves — a clamp back to the bottom and the operator nudging
//   inside the band both stay pinned;
// - above the band: an upward scroll is a smaller scrollTop with the content
//   NOT shorter (scrollHeight not below the last sample) — that unpins;
//   every other event leaves the pin state alone;
// - the first scroll event after a session switch has no previous sample
//   (`prev === null`): only the bottom-band rule can change the state, so a
//   position jump caused by the switch itself never reads as an upward
//   scroll.

/** 上一次滚动事件的采样：判「向上滚」（scrollTop 变小）要配对
 *  「内容没有变短」（scrollHeight 不小于上一次），只记 scrollTop 分不清
 *  操作员上滚和浏览器夹位置。 */
export interface ScrollSample {
  scrollTop: number
  scrollHeight: number
}

export interface ScrollPosition extends ScrollSample {
  clientHeight: number
}

/** 贴底带：离底不到它算贴底（保持/恢复吸底；「回到最新」不出现）。 */
export const NEAR_BOTTOM_PX = 80

/** 这次滚动位置离底部多远（像素）。 */
export const fromBottom = (pos: ScrollPosition): number =>
  pos.scrollHeight - pos.scrollTop - pos.clientHeight

/** 吸底判定：输入当前是否吸底、上一次与这一次的滚动采样（这次的还要
 *  clientHeight），输出是否吸底。「回到最新」的可见条件由此派生——已取消
 *  吸底（只可能是贴底带外的上滚取消的）且离底不小于贴底带。 */
export const nextPinned = (pinned: boolean, prev: ScrollSample | null, pos: ScrollPosition): boolean => {
  if (fromBottom(pos) < NEAR_BOTTOM_PX) return true
  if (prev !== null && pos.scrollTop < prev.scrollTop && pos.scrollHeight >= prev.scrollHeight) return false
  return pinned
}
