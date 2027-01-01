export type PageEdit = { Page: number; Turn: number }
export type Destination = 'first' | 'last' | 'before' | 'after'
type MovePlan = { ok: false; reason: string } | {
  ok: true
  pages: PageEdit[]
  /** Zero-based index of the first selected page in the result. */
  start: number
  count: number
  changed: boolean
}

// An anchor is an original PDF page number, never a changing thumbnail position.
// Collect in the current document order, independent of checkbox-click order.
export function planPageMove(
  pages: readonly PageEdit[], selected: readonly number[], destination: Destination, anchorText = '',
): MovePlan {
  const ids = new Set(selected)
  if (!ids.size) return { ok: false, reason: '请先勾选要移动的页面。' }
  const moving: PageEdit[] = [], rest: PageEdit[] = []
  for (const item of pages) (ids.has(item.Page) ? moving : rest).push(item)
  if (moving.length !== ids.size) return { ok: false, reason: '所选页面已变化，请重新选择。' }
  if (!rest.length) return { ok: false, reason: '已选全部页面，没有可移动的目标。' }
  let start = destination === 'last' ? rest.length : 0
  if (destination === 'before' || destination === 'after') {
    const raw = anchorText.trim(), anchor = Number(raw)
    if (!/^\d+$/.test(raw) || !Number.isSafeInteger(anchor) || anchor < 1)
      return { ok: false, reason: '请输入目标页的原页码。' }
    if (ids.has(anchor)) return { ok: false, reason: '目标页不能是已选页。' }
    const i = rest.findIndex(p => p.Page === anchor)
    if (i < 0) return { ok: false, reason: '找不到这个原页码，请检查是否已删除或超出范围。' }
    start = i + Number(destination === 'after')
  }
  const ordered = rest.slice(0, start).concat(moving, rest.slice(start))
  return { ok: true, pages: ordered, count: moving.length, start,
    changed: ordered.some((p, i) => p.Page !== pages[i].Page) }
}
