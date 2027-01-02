import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PROTOCOL } from '@/preview/pdfHost'
import LiveFilePreview from './LiveFilePreview.vue'

const A = '/api/v1/messages/msg_1/attachments'
type Routes = Record<string, () => Response>
let mounted: VueWrapper | null = null

function stub(routes: Routes) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    calls.push(url)
    const r = routes[url]
    return r ? r() : new Response('{}', { status: 404 })
  }))
  return calls
}
function show(file: { index?: number; filename: string; mime: string; size?: number }, slots: Record<string, string> = {}) {
  mounted = mount(LiveFilePreview, {
    props: { messageId: 'msg_1', index: file.index ?? 0, filename: file.filename, mime: file.mime, size: file.size ?? 1000 },
    slots,
    attachTo: document.body,
  })
  return mounted
}
afterEach(() => {
  mounted?.unmount()
  mounted = null
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const json = (o: unknown) => () => new Response(JSON.stringify(o), { headers: { 'Content-Type': 'application/json' } })

describe('a picture', () => {
  it('is an <img> of the attachment with no referrer, beside a Download button and the caller’s own actions', async () => {
    stub({})
    const w = show({ filename: 'photo.png', mime: 'image/png' }, { actions: '<button class="mine">Mine</button>' })
    await flushPromises()
    const img = w.get('img')
    expect(img.attributes('src')).toBe(`${A}/0`)
    expect(img.attributes('referrerpolicy')).toBe('no-referrer')
    expect(img.attributes('alt')).toBe('photo.png')
    expect(w.find('iframe').exists()).toBe(false)
    const dl = w.get('a[download]')
    expect(dl.text()).toContain('Download')
    expect(dl.attributes('href')).toBe(`${A}/0`)
    expect(w.find('.mine').exists()).toBe(true)
    expect(w.get('section').attributes('aria-label')).toBe('Preview of photo.png')
  })

  it('zooms with the keyboard: + - 0', async () => {
    stub({})
    const w = show({ filename: 'photo.png', mime: 'image/png' })
    const img = w.get('img')
    Object.defineProperty(img.element, 'naturalWidth', { value: 400 })
    Object.defineProperty(img.element, 'naturalHeight', { value: 300 })
    await img.trigger('load')
    const stage = w.get('.stage')
    await stage.trigger('keydown', { key: '+' })
    expect(w.get('.zoom').text()).toBe('125%')
    expect(img.attributes('style')).toContain('width: 500px')
    await stage.trigger('keydown', { key: '-' })
    await stage.trigger('keydown', { key: '-' })
    expect(w.get('.zoom').text()).toBe('75%')
    await stage.trigger('keydown', { key: '0' })
    expect(w.get('.zoom').text()).toBe('Fit')
    expect(w.text()).toContain('400 × 300 px')
  })

  it('says when the picture cannot be read', async () => {
    stub({})
    const w = show({ filename: 'broken.png', mime: 'image/png' })
    await w.get('img').trigger('error')
    expect(w.get('[role=alert]').text()).toMatch(/could not be read/)
    expect(w.find('a[download]').exists()).toBe(true)
  })

  it('is never an SVG: a card with a reason and a download, and nothing is fetched', async () => {
    const calls = stub({})
    const w = show({ filename: 'logo.svg', mime: 'image/svg+xml' })
    await flushPromises()
    expect(w.find('img').exists()).toBe(false)
    expect(w.text()).toContain('SVG pictures are not shown here')
    expect(w.get('a[download]').attributes('href')).toBe(`${A}/0`)
    expect(calls).toEqual([])
  })

  it('is a card above 15 MB', async () => {
    stub({})
    const w = show({ filename: 'big.jpg', mime: 'image/jpeg', size: 15 * 1024 * 1024 + 1 })
    expect(w.find('img').exists()).toBe(false)
    expect(w.text()).toMatch(/too large to show here \(the limit is 15 MB\)/)
  })
})

describe('a PDF', () => {
  const pdf = () => new Response(new Uint8Array([0x25, 0x50, 0x44, 0x46, 0x2d, 0x31]))
  const frameOf = (w: VueWrapper) => w.get('iframe').element as HTMLIFrameElement
  function fromHost(w: VueWrapper, data: object, source: unknown = frameOf(w).contentWindow, origin = 'null') {
    window.dispatchEvent(new MessageEvent('message', { data: { frk: PROTOCOL, ...data }, source: source as Window, origin }))
    return flushPromises()
  }

  it('is framed by the host with exactly allow-scripts, and the host gets the bytes only after it says ready', async () => {
    stub({ [`${A}/0`]: pdf })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    const f = frameOf(w)
    expect(f.getAttribute('sandbox')).toBe('allow-scripts')
    expect(f.getAttribute('src')).toBe('/pdf-host/index.html')
    expect(f.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(f.title).toBe('PDF: a.pdf')
    const post = vi.spyOn(f.contentWindow!, 'postMessage')
    await flushPromises() // the bytes arrive, the host is not ready
    expect(post).not.toHaveBeenCalled()

    await fromHost(w, { type: 'ready' })
    const sent = post.mock.calls.map((c) => (c[0] as { type: string }).type)
    expect(sent).toEqual(['theme', 'load'])
    const load = post.mock.calls[1] as unknown as [{ bytes: ArrayBuffer }, string, Transferable[]]
    expect(load[0]).toMatchObject({ frk: PROTOCOL, type: 'load' })
    expect(load[0].bytes.byteLength).toBe(6)
    expect(load[1]).toBe('*') // an opaque origin can be addressed no other way
    expect(load[2]).toEqual([load[0].bytes]) // transferred, not copied
  })

  it('announces the page, navigates, and zooms', async () => {
    stub({ [`${A}/0`]: pdf })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    const post = vi.spyOn(frameOf(w).contentWindow!, 'postMessage')
    await flushPromises()
    await fromHost(w, { type: 'ready' })
    await fromHost(w, { type: 'loaded', pages: 7, worker: 'worker' })
    await fromHost(w, { type: 'zoom', zoom: 1 })
    expect(w.find('.pbar').exists()).toBe(true)
    await fromHost(w, { type: 'page', n: 2 })
    expect(w.get('[role=status][aria-live=polite]').text()).toBe('Page 2 of 7')

    post.mockClear()
    await w.get('button[aria-label="Next page"]').trigger('click')
    expect(post.mock.calls[0]![0]).toMatchObject({ type: 'goto', page: 3 })
    await w.get('button[aria-label="Zoom in (+)"]').trigger('click')
    expect(post.mock.calls[1]![0]).toMatchObject({ type: 'zoom', mode: 'scale', zoom: 1.25 })
    await w.get('button[title^="Fit the page"]').trigger('click')
    expect(post.mock.calls[2]![0]).toMatchObject({ type: 'zoom', mode: 'fit' })
    const box = w.get('input[type=number]')
    ;(box.element as HTMLInputElement).value = '99' // past the end: stays on the last page
    await box.trigger('change')
    expect(post.mock.calls[3]![0]).toMatchObject({ type: 'goto', page: 7 })
    // + and - work from the host too, when the keyboard focus is inside the frame; they start from the zoom on screen.
    await fromHost(w, { type: 'zoom', zoom: 1 })
    await fromHost(w, { type: 'key', name: 'zoomOut' })
    expect(post.mock.calls[4]![0]).toMatchObject({ type: 'zoom', zoom: 0.75 })
  })

  it('ignores forged messages: from the page itself, another window, a claimed origin, or a wrong shape', async () => {
    stub({ [`${A}/0`]: pdf })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    const post = vi.spyOn(frameOf(w).contentWindow!, 'postMessage')
    await flushPromises()
    await fromHost(w, { type: 'ready' }, window, window.location.origin) // the app's own window
    await fromHost(w, { type: 'ready' }, null)
    await fromHost(w, { type: 'ready' }, {}) // some other window
    await fromHost(w, { type: 'ready' }, frameOf(w).contentWindow, 'https://evil.test')
    expect(post).not.toHaveBeenCalled() // no bytes went anywhere

    await fromHost(w, { type: 'ready' })
    await fromHost(w, { type: 'loaded', pages: 3, worker: 'worker' })
    await fromHost(w, { type: 'page', n: 2 })
    await fromHost(w, { type: 'page', n: 99999 }, {}) // forged source
    await fromHost(w, { type: 'page', n: '3' }) // wrong shape
    await fromHost(w, { type: 'error', reason: '<img src=x onerror=alert(1)>' })
    expect(w.get('[role=status][aria-live=polite]').text()).toBe('Page 2 of 3')
    expect(w.find('[role=alert]').exists()).toBe(false)
  })

  it('says in words why a PDF cannot be shown, and keeps the download', async () => {
    stub({ [`${A}/0`]: pdf })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    await flushPromises()
    await fromHost(w, { type: 'ready' })
    await fromHost(w, { type: 'error', reason: 'password' })
    expect(w.get('[role=alert]').text()).toMatch(/protected by a password/)
    expect(w.find('a[download]').exists()).toBe(true)
  })

  it('fails in words when the file is missing, when the server is unreachable, and when the viewer never starts', async () => {
    stub({ [`${A}/0`]: () => new Response('', { status: 404 }) })
    let w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    await flushPromises()
    expect(w.get('[role=alert]').text()).toMatch(/not found.*moved or deleted/)
    w.unmount()

    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))))
    w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    await flushPromises()
    expect(w.get('[role=alert]').text()).toMatch(/Can't reach the server/)
    w.unmount()

    vi.useFakeTimers()
    stub({ [`${A}/0`]: pdf })
    w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    await vi.advanceTimersByTimeAsync(20_001)
    expect(w.get('[role=alert]').text()).toMatch(/viewer did not start/)
  })

  it('is a card above 30 MB, and fetches nothing', async () => {
    const calls = stub({})
    const w = show({ filename: 'huge.pdf', mime: 'application/pdf', size: 30 * 1024 * 1024 + 1 })
    await flushPromises()
    expect(w.find('iframe').exists()).toBe(false)
    expect(w.text()).toMatch(/limit is 30 MB/)
    expect(calls).toEqual([])
  })

  it('stops listening and fetching when it is taken away', async () => {
    stub({ [`${A}/0`]: pdf })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    const f = frameOf(w)
    const post = vi.spyOn(f.contentWindow!, 'postMessage')
    w.unmount()
    mounted = null
    window.dispatchEvent(new MessageEvent('message', { data: { frk: PROTOCOL, type: 'ready' }, source: f.contentWindow as Window, origin: 'null' }))
    await flushPromises()
    expect(post).not.toHaveBeenCalled()
  })
})

describe('text', () => {
  it('is shown as text in a <pre>, never as HTML, and can wrap', async () => {
    stub({ [`${A}/0`]: () => new Response('<script>alert(1)</script>\n<b>bold</b>') })
    const w = show({ filename: 'notes.txt', mime: 'text/plain' })
    await flushPromises()
    const pre = w.get('pre')
    expect(pre.text()).toBe('<script>alert(1)</script>\n<b>bold</b>')
    expect(w.find('pre script').exists()).toBe(false)
    expect(w.find('pre b').exists()).toBe(false)
    expect(pre.classes()).not.toContain('wrap')
    await w.get('button[aria-pressed]').trigger('click')
    expect(w.get('pre').classes()).toContain('wrap')
    expect(w.find('[role=tablist]').exists()).toBe(false) // the text is what is shown: no second tab
  })

  it('shows only the start of a long text, and says so', async () => {
    stub({ [`${A}/0`]: () => new Response('x'.repeat(300 * 1024)) })
    const w = show({ filename: 'big.log', mime: 'text/plain', size: 300 * 1024 })
    await flushPromises()
    expect(w.get('pre').text()).toHaveLength(256 * 1024)
    expect(w.text()).toContain('Only the start of the text is shown')
  })

  it('shows a CSV as a table of cells that are text, never links or formulas', async () => {
    stub({ [`${A}/0`]: () => new Response('name,link\nada,=HYPERLINK("http://evil")\n"b, c",http://x.test') })
    const w = show({ filename: 'people.csv', mime: 'text/csv' })
    await flushPromises()
    expect(w.findAll('th').map((c) => c.text())).toEqual(['name', 'link'])
    expect(w.findAll('td').map((c) => c.text())).toEqual(['ada', '=HYPERLINK("http://evil")', 'b, c', 'http://x.test'])
    expect(w.find('td a').exists()).toBe(false)
    await w.findAll('button').find((b) => b.text() === 'Show as text')!.trigger('click')
    expect(w.get('pre').text()).toContain('ada,=HYPERLINK')
  })

  it('says what happened when the text cannot be loaded', async () => {
    stub({ [`${A}/0`]: () => new Response('', { status: 404 }) })
    const w = show({ filename: 'notes.txt', mime: 'text/plain' })
    await flushPromises()
    expect(w.get('[role=alert]').text()).toMatch(/not found/)
  })
})

describe('an Office file, and the Text tab of everything', () => {
  const docx = { filename: 'contract.docx', mime: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', size: 20_000 }

  it('is a card with its name, type and size, and the text opens on demand', async () => {
    const calls = stub({ [`${A}/0/text`]: json({ text: 'Dear sir,\nthe terms are…', source: 'extract', lang: '', note: '', truncated: false }) })
    const w = show(docx)
    await flushPromises()
    expect(w.find('img, iframe').exists()).toBe(false)
    expect(w.get('.facts').text()).toContain('Word document')
    expect(w.get('.facts').text()).toContain('contract.docx')
    expect(w.get('a[download]').attributes('href')).toBe(`${A}/0`)
    expect(calls).toEqual([]) // nothing is read until the person asks
    const tabs = w.findAll('[role=tab]')
    expect(tabs.map((t) => t.text())).toEqual(['Details', 'Text'])
    await tabs[1]!.trigger('click')
    await flushPromises()
    expect(calls).toEqual([`${A}/0/text`])
    expect(w.get('[role=tabpanel]:not([style*="display: none"]) pre').text()).toContain('the terms are')
    expect(tabs[1]!.attributes('aria-selected')).toBe('true')
  })

  it('says why there is no text, in the server’s words', async () => {
    stub({ [`${A}/0/text`]: json({ text: '', note: 'Waiting for the text to be read (OCR).' }) })
    const w = show({ filename: 'scan.png', mime: 'image/png' })
    await w.findAll('[role=tab]')[1]!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('Waiting for the text to be read (OCR).')
  })

  it('names the source of the text: the file itself, or OCR with its language', async () => {
    stub({ [`${A}/0/text`]: json({ text: 'Factuur 2025', source: 'ocr', lang: 'nld', note: '' }) })
    const w = show({ filename: 'scan.png', mime: 'image/png' })
    await w.findAll('[role=tab]')[1]!.trigger('click')
    await flushPromises()
    expect(w.get('[role=note]').text()).toBe('Read from the picture by OCR (nld)')
  })

  it('also has a Text tab for a PDF, and reports failures of it in words', async () => {
    stub({ [`${A}/0`]: () => new Response(new Uint8Array([1])), [`${A}/0/text`]: () => new Response('', { status: 502 }) })
    const w = show({ filename: 'a.pdf', mime: 'application/pdf' })
    expect(w.findAll('[role=tab]').map((t) => t.text())).toEqual(['Preview', 'Text'])
    await w.findAll('[role=tab]')[1]!.trigger('click')
    await flushPromises()
    expect(w.text()).toMatch(/mail server could not be reached/)
  })

  it('moves between its tabs with the arrow keys', async () => {
    stub({ [`${A}/0/text`]: json({ text: 'x' }) })
    const w = show(docx)
    const [first, second] = w.findAll('[role=tab]')
    expect(first!.attributes('tabindex')).toBe('0')
    expect(second!.attributes('tabindex')).toBe('-1')
    await w.get('[role=tablist]').trigger('keydown', { key: 'ArrowRight' })
    expect(second!.attributes('aria-selected')).toBe('true')
    await w.get('[role=tablist]').trigger('keydown', { key: 'Home' })
    expect(first!.attributes('aria-selected')).toBe('true')
  })

  it('never offers a risky file for viewing, and warns about it', async () => {
    const calls = stub({})
    const w = show({ filename: 'setup.exe', mime: 'application/octet-stream' })
    await flushPromises()
    expect(w.text()).toContain('Risky file')
    expect(w.get('[role=alert]').text()).toMatch(/never shown here/)
    expect(w.find('pre, img, iframe').exists()).toBe(false)
    expect(w.find('a[download]').exists()).toBe(true)
    expect(calls).toEqual([])
  })

  it('warns when the name and the type disagree, and shows nothing', async () => {
    stub({})
    const w = show({ filename: 'invoice.pdf', mime: 'application/x-msdownload' })
    expect(w.text()).toContain('Risky file')
    const w2 = show({ filename: 'invoice.pdf', mime: 'image/png' })
    expect(w2.find('img, iframe').exists()).toBe(false)
    expect(w2.text()).toMatch(/do not agree/)
    w2.unmount()
  })
})
