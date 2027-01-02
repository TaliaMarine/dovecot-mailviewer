// The decisions of the PDF preview host that need no browser: limits, scales and the shape of the messages it accepts.
// They live apart from host.mjs so that unit tests can reach them (web/src/preview/pdfHostLogic.test.ts).

/** Every message between the app and this page carries this tag, so stray messages are ignored at once. */
export const PROTOCOL = 'frk-pdf-host/1'

/** A document with more pages than this is refused: the page boxes alone would be a denial of service. */
export const MAX_PAGES = 2000
/** A page larger than this in either direction (PDF points, 1/72 inch) is not drawn. 14,400 is the limit of Acrobat. */
export const MAX_PAGE_POINTS = 20000
/** The most pixels one page canvas may have. The picture is made less sharp before it is made bigger than this. */
export const MAX_CANVAS_PIXELS = 8 * 1000 * 1000
/** The most page canvases alive at a time; the rest are released and drawn again when scrolled back into view. */
export const MAX_LIVE_PAGES = 8
/** The largest image pdf.js decodes, in pixels (a 16,000 by 16,000 image in one object would be a gigabyte). */
export const MAX_IMAGE_PIXELS = 64 * 1000 * 1000
/** The most text searched and the most hits kept when finding a word. */
export const MAX_FIND_PAGES = 500
export const MAX_FIND_HITS = 1000

/** CSS pixels per PDF point at 100%: a PDF point is 1/72 inch and a CSS pixel 1/96. */
export const CSS_UNITS = 96 / 72
export const MIN_ZOOM = 0.25
export const MAX_ZOOM = 5
/** Space around a page, in CSS pixels. */
export const GUTTER = 12

export const clampZoom = (z) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, Number.isFinite(z) ? z : 1))

/** The zoom (1 = 100%) that makes a page fill a pane of this width. */
export const fitWidthZoom = (paneWidth, pageWidthPoints) => clampZoom((Math.max(paneWidth, 1) - 2 * GUTTER) / (pageWidthPoints * CSS_UNITS))

/**
 * How sharp to draw a page: pixels per CSS pixel, within the canvas budget. `tooBig` is set when even a blurry picture
 * would not fit, or the page is beyond sense; the page is then left as a card.
 */
export function canvasPlan(cssWidth, cssHeight, dpr) {
  const want = Math.min(Math.max(dpr || 1, 1), 3)
  const area = cssWidth * cssHeight
  if (!(area > 0) || !Number.isFinite(area)) return { tooBig: true, scale: 0 }
  const limit = Math.sqrt(MAX_CANVAS_PIXELS / area)
  const scale = Math.min(want, limit)
  if (scale < 0.2) return { tooBig: true, scale: 0 }
  return { tooBig: false, scale, capped: scale < want }
}

/**
 * The page numbers (1-based) to keep drawn, in the order to draw them: the visible ones, then the page after the last and the
 * page before the first, never more than MAX_LIVE_PAGES. Visible pages come first so that what is on screen is never dropped
 * for what is only near it.
 */
export function livePages(visible, total) {
  if (visible.length === 0) return []
  const sorted = [...new Set(visible)].filter((n) => n >= 1 && n <= total).sort((a, b) => a - b)
  if (sorted.length === 0) return []
  const out = sorted.slice(0, MAX_LIVE_PAGES)
  const after = sorted[sorted.length - 1] + 1
  const before = sorted[0] - 1
  if (out.length < MAX_LIVE_PAGES && after <= total) out.push(after)
  if (out.length < MAX_LIVE_PAGES && before >= 1) out.push(before)
  return out
}

const COLOUR = /^[-+0-9a-z(),. /%]{1,80}$/i

/** A colour the app may hand over. Only plain colour functions: nothing that could carry a url() or end a declaration. */
export const isColour = (v) => typeof v === 'string' && COLOUR.test(v) && !/url|var|attr|expression|image/i.test(v)

/**
 * What the app may say to this page, or null. Everything is checked, because a message from anywhere else must do nothing.
 * Returns a fresh object holding only known fields.
 */
export function parseCommand(data) {
  if (!data || typeof data !== 'object' || data.frk !== PROTOCOL) return null
  switch (data.type) {
    case 'load':
      return data.bytes instanceof ArrayBuffer ? { type: 'load', bytes: data.bytes } : null
    case 'goto':
      return Number.isInteger(data.page) && data.page >= 1 && data.page <= MAX_PAGES ? { type: 'goto', page: data.page } : null
    case 'zoom':
      if (data.mode === 'fit') return { type: 'zoom', mode: 'fit' }
      return data.mode === 'scale' && typeof data.zoom === 'number' && Number.isFinite(data.zoom) ? { type: 'zoom', mode: 'scale', zoom: clampZoom(data.zoom) } : null
    case 'find':
      if (typeof data.query !== 'string' || data.query.length > 200) return null
      return data.dir === 'first' || data.dir === 'next' || data.dir === 'prev' ? { type: 'find', query: data.query, dir: data.dir } : null
    case 'theme':
      return isColour(data.paper) && isColour(data.ink) && isColour(data.frame) ? { type: 'theme', paper: data.paper, ink: data.ink, frame: data.frame } : null
    default:
      return null
  }
}

/** The pages and positions where `query` occurs, case-insensitively, in the text of each page. */
export function findHits(texts, query, cap = MAX_FIND_HITS) {
  const q = query.trim().toLowerCase()
  const hits = []
  if (!q) return hits
  for (let i = 0; i < texts.length && hits.length < cap; i++) {
    const t = (texts[i] ?? '').toLowerCase()
    let at = t.indexOf(q)
    let k = 0
    while (at !== -1 && hits.length < cap) {
      hits.push({ page: i + 1, nth: k++ })
      at = t.indexOf(q, at + q.length)
    }
  }
  return hits
}

/** Maps a failure of pdf.js to one of a few reasons the app knows how to say in words. Nothing of the file's own text passes. */
export function reasonOf(err) {
  const name = err && typeof err === 'object' ? String(err.name) : ''
  if (name === 'PasswordException') return 'password'
  if (name === 'InvalidPDFException') return 'invalid'
  if (name === 'MissingPDFException') return 'empty'
  if (name === 'AbortException') return 'aborted'
  return 'failed'
}
