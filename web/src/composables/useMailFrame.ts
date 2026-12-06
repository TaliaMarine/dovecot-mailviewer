import { onBeforeUnmount, ref } from 'vue'
import { openLink } from '@/mail/frame'

/**
 * Behaviour of the message iframe: its height follows its content, the real destination of a hovered link is
 * shown before anyone leaves (12 §5.4), and a click is intercepted and handled by us. With `navigate: false`
 * (the prototype) a click only shows what would have opened.
 */
export function useMailFrame(opts: { navigate: boolean }) {
  let iframe: HTMLIFrameElement | undefined
  /** Bind with :ref="setFrame". */
  const setFrame = (el: unknown) => {
    iframe = (el as HTMLIFrameElement | null) ?? undefined
  }
  const hoverUrl = ref<string | null>(null)
  const blockedNote = ref<string | null>(null)
  const frameHeight = ref(120)
  let ro: ResizeObserver | undefined

  function onLoad() {
    const d = iframe?.contentDocument
    if (!d) return
    ro?.disconnect()
    // Deferred a frame: resizing the iframe from inside its own observer would loop.
    ro = new ResizeObserver(() => requestAnimationFrame(() => (frameHeight.value = Math.ceil(d.documentElement.scrollHeight))))
    ro.observe(d.documentElement)
    frameHeight.value = Math.ceil(d.documentElement.scrollHeight)
    d.addEventListener('mouseover', (e) => {
      const a = (e.target as Element).closest?.('a')
      hoverUrl.value = a ? a.href : null
    })
    d.addEventListener('click', (e) => {
      const a = (e.target as Element).closest?.('a')
      if (!a) return
      e.preventDefault()
      if (opts.navigate) openLink(a.href)
      else blockedNote.value = a.href
    })
  }

  onBeforeUnmount(() => ro?.disconnect())
  return { setFrame, hoverUrl, blockedNote, frameHeight, onLoad }
}
