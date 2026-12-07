// The scroll container's pin decision for the runs page, as a pure function
// so the failure mode has a reproduction test (tests/scroll-follow.test.ts).
//
// While a run is going, the pinned follow races the content growth: the
// scroll event triggered by the follow itself can land at the moment the
// content has grown again, with the view still far from the bottom. Deciding
// 「吸底 = 离底不到 80px」 on every scroll event reads that moment as the
// operator scrolling away and cancels the follow mid-run — measured on a
// replaying run: over 16s the view trailed 771px growing to 1507px and never
// followed again. The rule instead:
// - only an upward scroll (this scrollTop smaller than the last) unpins;
// - coming back within the bottom band re-pins;
// - every other scroll event leaves the pin state alone — a downward user
//   scroll and a content-growth scroll alike;
// - the first scroll event after a session switch has no previous position
//   to compare against (`prevTop === null`), so a position jump caused by
//   the switch itself never reads as an upward scroll.

export interface ScrollPosition {
  scrollTop: number
  scrollHeight: number
  clientHeight: number
}

/** 贴底带：离底不到它算贴底（恢复吸底；「回到最新」不出现）。 */
export const NEAR_BOTTOM_PX = 80

/** 这次滚动位置离底部多远（像素）。 */
export const fromBottom = (pos: ScrollPosition): number =>
  pos.scrollHeight - pos.scrollTop - pos.clientHeight

/** 吸底判定：输入当前是否吸底、上一次与这一次的滚动位置，输出是否吸底。
 *  「回到最新」的可见条件由此派生——已取消吸底（只可能是向上滚取消的）
 *  且离底不小于贴底带。 */
export const nextPinned = (pinned: boolean, prevTop: number | null, pos: ScrollPosition): boolean => {
  if (prevTop !== null && pos.scrollTop < prevTop) return false
  if (fromBottom(pos) < NEAR_BOTTOM_PX) return true
  return pinned
}
