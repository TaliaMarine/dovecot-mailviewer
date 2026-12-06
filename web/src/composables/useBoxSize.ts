import { ref, type Ref } from 'vue'
import { useResizeObserver } from '@vueuse/core'

/**
 * The content size of an element. Updates are applied on the next frame: resizing something from inside its
 * own ResizeObserver callback makes the browser report "ResizeObserver loop completed with undelivered
 * notifications", which Vite's dev overlay shows as an error.
 */
export function useBoxSize(el: Ref<HTMLElement | null | undefined>, initial = { width: 0, height: 0 }) {
  const width = ref(initial.width)
  const height = ref(initial.height)
  let pending = 0
  useResizeObserver(el, ([entry]) => {
    if (!entry) return
    const { width: w, height: h } = entry.contentRect
    cancelAnimationFrame(pending)
    pending = requestAnimationFrame(() => {
      width.value = w
      height.value = h
    })
  })
  return { width, height }
}
