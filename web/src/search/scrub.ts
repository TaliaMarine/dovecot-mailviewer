// Dragging across the timeline (docs/spec/20 P2, 12 §4): which bar is under the pointer. The bars are laid side by
// side with small gaps, and the pointer may be anywhere, even past either end while the drag goes on, so the answer is
// the bar nearest to the pointer, never "none".

export interface Span {
  left: number
  right: number
}

/** The index of the span nearest to x. With no spans there is no answer. */
export function nearestSpan(spans: readonly Span[], x: number): number {
  let best = -1
  let bestDistance = Infinity
  spans.forEach((s, i) => {
    const d = x < s.left ? s.left - x : x > s.right ? x - s.right : 0
    if (d < bestDistance) {
      best = i
      bestDistance = d
    }
  })
  return best
}

/** How far the pointer must move, in pixels, before a press becomes a drag. A shorter movement is still a click. */
export const DRAG_THRESHOLD = 4

/** The nearest span whose month has mail: the drag can only land where there is something to open. */
export function nearestWithMail(spans: readonly Span[], hasMail: readonly boolean[], x: number): number {
  let best = -1
  let bestDistance = Infinity
  spans.forEach((s, i) => {
    if (!hasMail[i]) return
    const d = x < s.left ? s.left - x : x > s.right ? x - s.right : 0
    if (d < bestDistance) {
      best = i
      bestDistance = d
    }
  })
  return best
}
