// The app's side of the PDF preview host (docs/spec/15 §6.3, decision FB-A3; the host itself is web/pdf-host/).
//
// The host is a page served by this app in an iframe that has an opaque origin: sandbox="allow-scripts" and NEVER
// allow-same-origin. pdf.js, which reads whatever a stranger attached, runs only there. It cannot touch the app's cookies,
// storage or DOM, and the app cannot script it; the two talk by postMessage, and this module is the one place that decides
// what is accepted from it. safety.test.ts binds every <iframe> of the app to one of the two sandbox constants.

/** The sandbox of the PDF host: exactly allow-scripts. It must never contain allow-same-origin. */
export const PDF_HOST_SANDBOX = 'allow-scripts'
/** Where the host's page is served from (internal/webui, and the dev server's plugin in development). */
export const PDF_HOST_URL = '/pdf-host/index.html'
/** Every message either way carries this tag. */
export const PROTOCOL = 'frk-pdf-host/1'

/** Why the host could not show a file, as a fixed set: nothing of what the file says passes through. */
export type HostErrorReason = 'password' | 'invalid' | 'empty' | 'aborted' | 'failed' | 'too-many-pages'
export type HostKey = 'zoomIn' | 'zoomOut' | 'fit' | 'next' | 'prev'

export type HostEvent =
  | { type: 'ready' }
  | { type: 'loaded'; pages: number; worker: 'worker' | 'main-thread' }
  | { type: 'page'; n: number }
  | { type: 'zoom'; zoom: number }
  | { type: 'error'; reason: HostErrorReason; pages?: number }
  | { type: 'found'; count: number; at: number }
  | { type: 'key'; name: HostKey }

const REASONS: readonly string[] = ['password', 'invalid', 'empty', 'aborted', 'failed', 'too-many-pages']
const KEYS: readonly string[] = ['zoomIn', 'zoomOut', 'fit', 'next', 'prev']
const isCount = (v: unknown, max = 1_000_000): v is number => Number.isInteger(v) && (v as number) >= 0 && (v as number) <= max

/** The message as the app understands it, or null for anything that is not exactly one of the host's messages. */
export function parseHostEvent(data: unknown): HostEvent | null {
  if (typeof data !== 'object' || data === null || Array.isArray(data)) return null
  const d = data as Record<string, unknown>
  if (d.frk !== PROTOCOL) return null
  switch (d.type) {
    case 'ready':
      return { type: 'ready' }
    case 'loaded':
      return isCount(d.pages, 2000) && d.pages >= 1 && (d.worker === 'worker' || d.worker === 'main-thread') ? { type: 'loaded', pages: d.pages, worker: d.worker } : null
    case 'page':
      return isCount(d.n, 2000) && d.n >= 1 ? { type: 'page', n: d.n } : null
    case 'zoom':
      return typeof d.zoom === 'number' && Number.isFinite(d.zoom) && d.zoom >= 0.05 && d.zoom <= 10 ? { type: 'zoom', zoom: d.zoom } : null
    case 'error':
      if (typeof d.reason !== 'string' || !REASONS.includes(d.reason)) return null
      return { type: 'error', reason: d.reason as HostErrorReason, ...(isCount(d.pages) ? { pages: d.pages } : {}) }
    case 'found':
      return isCount(d.count, 1000) && isCount(d.at, 1000) && d.at <= d.count ? { type: 'found', count: d.count, at: d.at } : null
    case 'key':
      return typeof d.name === 'string' && KEYS.includes(d.name) ? { type: 'key', name: d.name as HostKey } : null
    default:
      return null
  }
}

/**
 * The host's message in a `message` event, or null when it is not one: it must come from the window of THE host frame this
 * component made (not from the page, another frame or a pop-up), from an opaque origin (the frame has none, so its messages
 * say "null"), and have exactly the shape above.
 */
export function fromFrame(event: Pick<MessageEvent, 'source' | 'origin' | 'data'>, frameWindow: Window | null | undefined): HostEvent | null {
  if (!frameWindow || event.source !== frameWindow || event.origin !== 'null') return null
  return parseHostEvent(event.data)
}

/** What the app asks of the host. `postMessage` with "*" is the only way to reach an opaque origin; the host answers nobody else. */
export const command = {
  load: (bytes: ArrayBuffer) => ({ frk: PROTOCOL, type: 'load', bytes }),
  goto: (page: number) => ({ frk: PROTOCOL, type: 'goto', page }),
  fit: () => ({ frk: PROTOCOL, type: 'zoom', mode: 'fit' }),
  zoom: (zoom: number) => ({ frk: PROTOCOL, type: 'zoom', mode: 'scale', zoom }),
  find: (query: string, dir: 'first' | 'next' | 'prev') => ({ frk: PROTOCOL, type: 'find', query, dir }),
  theme: (paper: string, ink: string, frame: string) => ({ frk: PROTOCOL, type: 'theme', paper, ink, frame }),
} as const

/** In words, for the person. */
export const HOST_ERROR_WORDS: Record<HostErrorReason, string> = {
  password: 'This PDF is protected by a password, so it cannot be shown here. Download it to open it.',
  invalid: 'This file is not a readable PDF (it may be damaged, or not a PDF at all). Download it to try another program.',
  empty: 'This PDF has no pages to show.',
  aborted: 'Reading this PDF was stopped.',
  failed: 'This PDF could not be shown here. Download it to open it with another program.',
  'too-many-pages': 'This PDF has too many pages to show here. Download it to open it.',
}

export const ZOOM_STEPS = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 4, 5] as const
/** The next zoom step above or below a zoom (1 = 100%). */
export function stepZoom(current: number, dir: 1 | -1): number {
  if (dir === 1) return ZOOM_STEPS.find((z) => z > current + 0.001) ?? ZOOM_STEPS[ZOOM_STEPS.length - 1]!
  return [...ZOOM_STEPS].reverse().find((z) => z < current - 0.001) ?? ZOOM_STEPS[0]!
}
