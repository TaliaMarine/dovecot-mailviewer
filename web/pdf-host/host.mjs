// The PDF preview host (docs/spec/15 §6.3, decision FB-A3).
//
// This page runs in an iframe with sandbox="allow-scripts" and no allow-same-origin, so it has an opaque origin: it cannot
// read the app's cookies, storage or DOM, and the app cannot script it. pdf.js, which parses whatever a stranger attached,
// runs here and nowhere else. The app hands over the bytes by postMessage and gets back only counts and a few fixed words.
//
// Nothing the file says is trusted: scripting, eval, forms, XFA and links are off, the page's CSP forbids every request but
// this server's own static files, and the sizes of pages, canvases and images are capped (logic.mjs).
import {
  CSS_UNITS, GUTTER, MAX_FIND_PAGES, MAX_IMAGE_PIXELS, MAX_PAGE_POINTS, MAX_PAGES, PROTOCOL,
  canvasPlan, fitWidthZoom, findHits, livePages, parseCommand, reasonOf, clampZoom,
} from './logic.mjs'

const vendor = new URL('./vendor/', import.meta.url)
const scroller = document.getElementById('scroller')
const pagesEl = document.getElementById('pages')
const noteEl = document.getElementById('note')

const send = (msg) => window.parent.postMessage({ frk: PROTOCOL, ...msg }, '*')
const fail = (reason) => {
  noteEl.hidden = false
  noteEl.textContent = 'This file cannot be shown here.'
  send({ type: 'error', reason })
}

let pdfjs
let doc = null
let pages = [] // { n, el, canvas, text, state, task, render }
let mode = { fit: true, zoom: 1 }
let firstSize = { w: 612, h: 792 } // points; stands in for pages that were not opened yet
let current = 0
let generation = 0 // bumped when the layout changes, so a stale render knows to stop
const visible = new Set()
let pumping = false
let findState = { query: '', hits: [], at: -1, texts: null }

async function loadLibrary() {
  if (pdfjs) return pdfjs
  pdfjs = await import(new URL('pdf.min.mjs', vendor).href)
  pdfjs.GlobalWorkerOptions.workerSrc = new URL('pdf.worker.min.mjs', vendor).href
  return pdfjs
}

/**
 * A real worker, so that parsing and drawing do not freeze the page. An opaque-origin frame cannot start a module worker or
 * load one from a URL, but it can start a classic one from a blob, and the server publishes pdf.js' worker as a classic script
 * (vite-plugins/pdfHost.ts). When that fails for any reason, pdf.js runs its worker on this page's own thread: slower, same result.
 */
async function startWorker(lib) {
  try {
    const res = await fetch(new URL('pdf.worker.classic.js', vendor), { credentials: 'omit' })
    if (!res.ok) throw new Error('no worker file')
    const url = URL.createObjectURL(new Blob([await res.text()], { type: 'text/javascript' }))
    const port = new Worker(url)
    const worker = new lib.PDFWorker({ port })
    return { worker, kind: 'worker' }
  } catch {
    return { worker: undefined, kind: 'main-thread' }
  }
}

/** The zoom that is in effect: the chosen one, or the one that fits the first page to the pane. */
const effectiveZoom = () => (mode.fit ? fitWidthZoom(scroller.clientWidth, firstSize.w) : mode.zoom)

function sizeOf(p) {
  const z = effectiveZoom() * CSS_UNITS
  const w = p.size?.w ?? firstSize.w
  const h = p.size?.h ?? firstSize.h
  return { w: Math.max(1, Math.round(w * z)), h: Math.max(1, Math.round(h * z)), scale: z }
}

function layout() {
  for (const p of pages) {
    const s = sizeOf(p)
    p.el.style.width = `${s.w}px`
    p.el.style.height = `${s.h}px`
  }
}

/** The state of a page is on its element too, for the tests and for anyone inspecting the frame. */
function setState(p, state) {
  p.state = state
  p.el.dataset.state = state
}

function release(p) {
  p.render?.cancel?.()
  p.task = null
  setState(p, 'idle')
  p.canvas.width = 0
  p.canvas.height = 0
  p.text.replaceChildren()
  for (const note of p.el.querySelectorAll('.skip')) note.remove()
  p.proxy?.cleanup?.()
  p.proxy = null
}

async function draw(p, gen) {
  const page = await doc.getPage(p.n)
  if (gen !== generation) return
  p.proxy = page
  const base = page.getViewport({ scale: 1 })
  p.size = { w: base.width, h: base.height }
  if (p.n === 1) firstSize = { w: base.width, h: base.height }
  const s = sizeOf(p)
  p.el.style.width = `${s.w}px`
  p.el.style.height = `${s.h}px`
  const skip = (why) => {
    const note = document.createElement('p')
    note.className = 'skip'
    note.textContent = why
    p.el.append(note)
    setState(p, 'skipped')
  }
  if (base.width > MAX_PAGE_POINTS || base.height > MAX_PAGE_POINTS) return skip('This page is too large to show. Download the file to see it.')
  const plan = canvasPlan(s.w, s.h, window.devicePixelRatio)
  if (plan.tooBig) return skip('This page is too large to show. Download the file to see it.')

  const viewport = page.getViewport({ scale: s.scale })
  p.canvas.width = Math.max(1, Math.floor(s.w * plan.scale))
  p.canvas.height = Math.max(1, Math.floor(s.h * plan.scale))
  const ctx = p.canvas.getContext('2d', { alpha: false })
  const task = page.render({ canvas: p.canvas, canvasContext: ctx, viewport: page.getViewport({ scale: s.scale * plan.scale }), background: 'white' })
  p.render = task
  await task.promise
  if (gen !== generation || p.state !== 'rendering') return

  p.text.style.setProperty('--total-scale-factor', String(viewport.scale))
  const layer = new pdfjs.TextLayer({ textContentSource: page.streamTextContent(), container: p.text, viewport })
  p.layer = layer
  await layer.render()
  if (gen !== generation || p.state !== 'rendering') return
  setState(p, 'done')
  markHits(p)
}

async function pump() {
  if (pumping || !doc) return
  pumping = true
  try {
    for (;;) {
      const gen = generation
      const want = livePages([...visible], pages.length)
      // Let go of what is far from the screen, then draw what is near it, nearest the top first.
      for (const p of pages) if (p.state !== 'idle' && !want.includes(p.n)) release(p)
      const next = want.map((n) => pages[n - 1]).find((p) => p && p.state === 'idle')
      if (!next) break
      setState(next, 'rendering')
      try {
        await draw(next, gen)
      } catch (err) {
        if (err?.name !== 'RenderingCancelledException' && gen === generation) {
          setState(next, 'skipped')
          const note = document.createElement('p')
          note.className = 'skip'
          note.textContent = 'This page could not be drawn.'
          next.el.append(note)
        } else if (gen === generation) {
          setState(next, 'idle')
        }
      }
    }
  } finally {
    pumping = false
  }
}

function build(count) {
  pagesEl.replaceChildren()
  pages = []
  const observer = new IntersectionObserver(
    (entries) => {
      for (const e of entries) {
        const n = Number(e.target.dataset.page)
        if (e.isIntersecting) visible.add(n)
        else visible.delete(n)
      }
      void pump()
      reportPage()
    },
    { root: scroller },
  )
  for (let n = 1; n <= count; n++) {
    const el = document.createElement('div')
    el.className = 'page'
    el.dataset.page = String(n)
    el.setAttribute('role', 'img')
    el.setAttribute('aria-label', `Page ${n} of ${count}`)
    const canvas = document.createElement('canvas')
    canvas.width = 0 // no pixels until the page is drawn
    canvas.height = 0
    canvas.setAttribute('aria-hidden', 'true')
    const text = document.createElement('div')
    text.className = 'textLayer'
    el.append(canvas, text)
    pagesEl.append(el)
    pages.push({ n, el, canvas, text, state: 'idle', size: null })
    el.dataset.state = 'idle'
    observer.observe(el)
  }
  layout()
}

/** The page that holds the top third of the pane: the one the reader is looking at. */
function reportPage() {
  if (!pages.length) return
  const top = scroller.getBoundingClientRect().top
  const line = top + scroller.clientHeight / 3
  let now = 1
  for (const p of pages) {
    if (!visible.has(p.n)) continue
    const r = p.el.getBoundingClientRect()
    now = p.n
    if (r.bottom >= line) break
  }
  if (now !== current) {
    current = now
    send({ type: 'page', n: now })
  }
}

let scrollQueued = false
scroller.addEventListener('scroll', () => {
  if (scrollQueued) return
  scrollQueued = true
  requestAnimationFrame(() => {
    scrollQueued = false
    reportPage()
  })
})

function goto(n) {
  const p = pages[Math.min(Math.max(n, 1), pages.length) - 1]
  if (!p) return
  scroller.scrollTop = p.el.offsetTop - GUTTER
  reportPage()
}

/** Tells the app the zoom in effect, so that its + and - start from what is on screen when the page is fitted to the width. */
function reportZoom() {
  send({ type: 'zoom', zoom: Math.round(effectiveZoom() * 1000) / 1000 })
}

function relayout() {
  const anchor = current || 1
  generation++
  for (const p of pages) if (p.state !== 'idle') release(p)
  layout()
  goto(anchor)
  reportZoom()
  void pump()
}

// ---- finding ------------------------------------------------------------------------------------------------------
async function pageTexts() {
  if (findState.texts) return findState.texts
  const texts = []
  const last = Math.min(pages.length, MAX_FIND_PAGES)
  for (let n = 1; n <= last; n++) {
    const page = await doc.getPage(n)
    const content = await page.getTextContent()
    texts.push(content.items.map((i) => (typeof i.str === 'string' ? i.str : '')).join(''))
    page.cleanup()
  }
  findState.texts = texts
  return texts
}

function markHits(p) {
  const q = findState.query.trim().toLowerCase()
  const spans = p.text.querySelectorAll(':scope > span, .markedContent > span')
  for (const s of spans) s.classList.remove('hit', 'current')
  if (!q) return
  const want = findState.hits[findState.at]
  let k = 0
  for (const s of spans) {
    const t = (s.textContent ?? '').toLowerCase()
    let at = t.indexOf(q)
    if (at === -1) continue
    s.classList.add('hit')
    while (at !== -1) {
      if (want && want.page === p.n && k === want.nth) s.classList.add('current')
      k++
      at = t.indexOf(q, at + q.length)
    }
  }
}

async function find(query, dir) {
  if (!doc) return
  const q = query.trim()
  if (q !== findState.query || dir === 'first') {
    const texts = await pageTexts()
    findState = { ...findState, query: q, hits: findHits(texts, q), at: -1 }
  }
  const n = findState.hits.length
  if (n) findState.at = dir === 'prev' ? (findState.at - 1 + n) % n : (findState.at + 1) % n
  else findState.at = -1
  for (const p of pages) if (p.state === 'done') markHits(p)
  const hit = findState.hits[findState.at]
  send({ type: 'found', count: n, at: hit ? findState.at + 1 : 0 })
  if (hit) goto(hit.page)
}

// ---- loading ------------------------------------------------------------------------------------------------------
async function open(bytes) {
  if (doc) return // one document per frame: the app makes a fresh frame for the next file
  if (bytes.byteLength === 0) return fail('empty')
  let lib
  try {
    lib = await loadLibrary()
  } catch {
    return fail('failed')
  }
  const base = vendor.href
  const { worker, kind } = await startWorker(lib)
  const task = lib.getDocument({
    worker,
    data: new Uint8Array(bytes),
    // The document is hostile until proven otherwise: nothing in it may run, fetch, or ask.
    isEvalSupported: false,
    enableScripting: false,
    enableXfa: false,
    disableAutoFetch: true,
    disableStream: true,
    disableRange: true,
    stopAtErrors: false,
    maxImageSize: MAX_IMAGE_PIXELS,
    useSystemFonts: false,
    verbosity: 0,
    cMapUrl: `${base}cmaps/`,
    cMapPacked: true,
    standardFontDataUrl: `${base}standard_fonts/`,
    wasmUrl: `${base}wasm/`,
    iccUrl: `${base}iccs/`,
  })
  task.onPassword = () => fail('password') // never asks: a prompt would be one more thing a file can make the reader do
  try {
    doc = await task.promise
  } catch (err) {
    return fail(reasonOf(err))
  }
  if (doc.numPages < 1) return fail('empty')
  if (doc.numPages > MAX_PAGES) {
    const n = doc.numPages
    doc = null
    void task.destroy().catch(() => {})
    send({ type: 'error', reason: 'too-many-pages', pages: n })
    noteEl.hidden = false
    noteEl.textContent = 'This file cannot be shown here.'
    return
  }
  try {
    const first = await doc.getPage(1)
    const v = first.getViewport({ scale: 1 })
    if (v.width <= MAX_PAGE_POINTS && v.height <= MAX_PAGE_POINTS) firstSize = { w: v.width, h: v.height }
    first.cleanup()
  } catch (err) {
    return fail(reasonOf(err))
  }
  build(doc.numPages)
  send({ type: 'loaded', pages: doc.numPages, worker: kind })
  reportZoom()
  reportPage()
  void pump()
}

// ---- the app's side of the conversation -----------------------------------------------------------------------
window.addEventListener('message', (event) => {
  // Only the page that framed this one, and only a message of the known shape. Anything else is ignored.
  if (event.source !== window.parent) return
  const cmd = parseCommand(event.data)
  if (!cmd) return
  switch (cmd.type) {
    case 'load':
      // Whatever goes wrong in opening, the app is told in the same fixed words, and is never left waiting.
      open(cmd.bytes).catch(() => fail('failed'))
      break
    case 'goto':
      goto(cmd.page)
      break
    case 'zoom':
      mode = cmd.mode === 'fit' ? { fit: true, zoom: mode.zoom } : { fit: false, zoom: clampZoom(cmd.zoom) }
      if (doc) relayout()
      break
    case 'find':
      void find(cmd.query, cmd.dir)
      break
    case 'theme': {
      const root = document.documentElement.style
      root.setProperty('--host-paper', cmd.paper)
      root.setProperty('--host-ink', cmd.ink)
      root.setProperty('--host-frame', cmd.frame)
      break
    }
  }
})

let resizeTimer = 0
new ResizeObserver(() => {
  if (!doc || !mode.fit) return
  clearTimeout(resizeTimer)
  resizeTimer = setTimeout(relayout, 120)
}).observe(scroller)

// Keys the app handles for the viewer, so that + - 0 work whether the focus is in the toolbar or in the pages.
scroller.addEventListener('keydown', (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey) return
  const names = { '+': 'zoomIn', '=': 'zoomIn', '-': 'zoomOut', 0: 'fit', n: 'next', p: 'prev' }
  const name = names[e.key]
  if (name) {
    e.preventDefault()
    send({ type: 'key', name })
  }
})

send({ type: 'ready' })
