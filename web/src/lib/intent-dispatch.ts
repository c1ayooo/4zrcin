/**
 * Explicitly dispatch a selected set of directions, one admission call each.
 * The batch is a convenience over the single-intent route: every row still
 * goes through the same capacity/pause/stop checks, and a refusal must not hide
 * the rows that did start — the caller renders both counts instead of turning
 * the whole batch into one generic failure.
 */
export async function dispatchIntentBatch(
  ids: string[],
  run: (id: string) => Promise<unknown>,
): Promise<{ started: number; refused: string[] }> {
  const refused: string[] = []
  let started = 0
  for (const id of ids) {
    try {
      await run(id)
      started += 1
    } catch (e) {
      refused.push(`${id}：${e instanceof Error ? e.message : String(e)}`)
    }
  }
  return { started, refused }
}
