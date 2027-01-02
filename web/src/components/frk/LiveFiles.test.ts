import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { file, json, TREE, dir } from '@/files/fixtures'
import LiveFiles from './LiveFiles.vue'

const items = [file('a', {}, 1), file('b', { filename: 'scan.png', kind: 'image', mime: 'image/png', labels: [] }, 2)]

function stack(opts: { tree?: typeof TREE; files?: (q: URLSearchParams) => Response | undefined } = {}) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const p = url.pathname.replace('/api/v1', '')
    calls.push(`${p}${url.search}`)
    if (p === '/files/dirs') return json({ root: 'label', path: [], dirs: (opts.tree ?? TREE)[url.searchParams.getAll('path').join('/')] ?? [] })
    if (p === '/files') return opts.files?.(url.searchParams) ?? json({ root: 'label', path: [], recursive: false, items, total: items.length, pending: 0 })
    if (p === '/search/parse') return json({ chips: [{ text: 'ext:pdf', from: 0, to: 7, negated: false, without: '', flipped: '' }] })
    return json({ detail: 'no route' }, 404)
  }))
  return calls
}
afterEach(() => vi.unstubAllGlobals())

async function place(query: Record<string, string | string[]> = { v: 'files' }, props: Record<string, unknown> = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div />' } }] })
  await router.push({ path: '/', query })
  await router.isReady()
  const w = mount(LiveFiles, {
    props,
    attachTo: document.body,
    global: { plugins: [router], stubs: { LiveFilePreview: { template: '<div class="stub" />' } } },
  })
  await flushPromises()
  return { w, router }
}
const click = async (w: Awaited<ReturnType<typeof place>>['w'], name: string | RegExp) => {
  const b = w.findAll('button').find((x) => (typeof name === 'string' ? x.text() === name : name.test(x.text())))
  if (!b) throw new Error(`no button ${name}`)
  await b.trigger('click')
  await flushPromises()
}

describe('the Files place', () => {
  it('opens at the top of the labels, from an address with nothing in it, and lists every file', async () => {
    const calls = stack()
    const { w } = await place()
    expect(w.find('h1').text()).toBe('Files')
    expect(calls).toContain('/files?root=label&recursive=true&sort=recent&limit=50')
    expect(w.findAll('[role="option"]')).toHaveLength(2)
    expect(w.find('.midhead .count').text()).toBe('2 files')
    expect(w.find('[role="status"][aria-live="polite"]').text()).toBe('2 files in Labels')
    // The top of a root holds no file itself, so subfolders are always in, and the box says why.
    const box = w.find('.rec input').element as HTMLInputElement
    expect([box.checked, box.disabled]).toEqual([true, true])
  })

  it('reads its state from the address: root, directory, scope, subfolders', async () => {
    const calls = stack()
    const { w } = await place({ v: 'files', root: 'label', path: ['Clients', 'Acme'], fq: 'ext:pdf', recursive: '1' })
    expect(calls.some((c) => c.startsWith('/files?') && c.includes('path=Clients&path=Acme') && c.includes('recursive=true') && c.includes('q=ext%3Apdf'))).toBe(true)
    expect((w.find('input[type="search"]').element as HTMLInputElement).value).toBe('ext:pdf')
    expect(w.find('.crumbs').text()).toContain('Clients')
    expect(w.find('.crumbs [aria-current="page"]').text()).toBe('Acme')
    expect((w.find('.rec input').element as HTMLInputElement).checked).toBe(true)
  })

  it('writes what the person does to the address, and leaves the rest of it alone', async () => {
    stack()
    const { w, router } = await place({ v: 'files', m: 'msg_keep', f: 'INBOX' })
    await w.findAll('[role="treeitem"]')[0]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toMatchObject({ v: 'files', m: 'msg_keep', f: 'INBOX', root: 'label', path: ['Clients'] })
    await w.findAll('[role="option"]')[0]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.file).toBe('a'.repeat(64))
    await click(w, 'Types')
    expect(router.currentRoute.value.query).toMatchObject({ root: 'type', m: 'msg_keep' })
    expect(router.currentRoute.value.query.path).toBeUndefined()
    expect(router.currentRoute.value.query.file).toBeUndefined()
  })

  it('follows Back: a directory that is left returns when the address does', async () => {
    const calls = stack()
    const { w, router } = await place()
    await w.findAll('[role="treeitem"]')[0]!.trigger('click')
    await flushPromises()
    expect(w.find('.crumbs [aria-current="page"]').text()).toBe('Clients')
    router.back()
    await flushPromises()
    await new Promise((r) => setTimeout(r, 0))
    await flushPromises()
    expect(w.find('.crumbs [aria-current="page"]').text()).toBe('Labels')
    expect(calls.filter((c) => c.startsWith('/files?')).length).toBeGreaterThan(1)
  })

  it('scopes by a search: the box, the hints, the pill, the chips, and the address', async () => {
    const calls = stack()
    const { w, router } = await place()
    const hints = w.findAll('.hints .example')
    expect(hints.map((h) => h.attributes('aria-label'))).toEqual(['Only PDFs: ext:pdf', 'Words inside files: attachment:invoice', 'From last year: newer:1y'])
    await hints[1]!.trigger('click')
    await flushPromises()
    expect((w.find('input[type="search"]').element as HTMLInputElement).value).toBe('attachment:invoice')
    expect(w.find('.pill').text()).toContain('Scope: attachment:invoice')
    expect(calls.some((c) => c.startsWith('/files?') && c.includes('q=attachment%3Ainvoice'))).toBe(true)
    expect(calls.some((c) => c.startsWith('/files/dirs?') && c.includes('q=attachment%3Ainvoice'))).toBe(true)
    expect(router.currentRoute.value.query.fq).toBe('attachment:invoice')
    expect(w.find('.chips').exists()).toBe(true)
    await w.find('.pill .x').trigger('click')
    await flushPromises()
    expect(w.find('.pill').exists()).toBe(false)
    expect(router.currentRoute.value.query.fq).toBeUndefined()
  })

  it('runs the scope by itself after a pause in typing, and at once on Enter', async () => {
    vi.useFakeTimers()
    try {
      const calls = stack()
      const { w } = await place()
      const input = w.find('input[type="search"]')
      await input.setValue('from:alice')
      expect(calls.some((c) => c.includes('from%3Aalice'))).toBe(false)
      await vi.advanceTimersByTimeAsync(800)
      await flushPromises()
      expect(calls.some((c) => c.startsWith('/files?') && c.includes('q=from%3Aalice'))).toBe(true)
      await input.setValue('from:bob')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(calls.some((c) => c.startsWith('/files?') && c.includes('q=from%3Abob'))).toBe(true)
    } finally {
      vi.useRealTimers()
    }
  })

  it('explains a search the server refuses, under the box, with a way to the search help', async () => {
    stack({ files: (q) => (q.get('q') ? json({ type: 'about:blank', status: 400, detail: 'Nothing after from:' }, 400) : undefined) })
    const { w } = await place({ v: 'files', fq: 'from:' })
    expect(w.find('.refusal').text()).toContain('Nothing after from:')
    await w.find('.refusal .helplink').trigger('click')
    expect(w.emitted('help')!.some((e) => e[0] === 'search' && e[1] === 'what-is-refused-and-what-to-use-instead')).toBe(true)
  })

  it('says how many messages are still being read', async () => {
    stack({ files: () => json({ root: 'label', path: [], recursive: true, items, total: 2, pending: 5 }) })
    const { w } = await place()
    expect(w.find('.pending').text()).toBe('5 messages are still being read: the list is not complete yet.')
  })

  it('keeps the actions off at the top of a root, says why, and turns them on with a scope', async () => {
    stack()
    const { w } = await place()
    const actions = () => w.findAll('.bulk .act').map((b) => (b.element as HTMLButtonElement).disabled)
    expect(w.findAll('.bulk .act').map((b) => b.text())).toEqual(['Label these…', 'Export these…', 'Add to a case…'])
    expect(actions()).toEqual([true, true, true])
    expect(w.find('.note').text()).toContain('Open a directory, or narrow the scope')
    await w.findAll('.hints .example')[0]!.trigger('click')
    await flushPromises()
    expect(actions()).toEqual([false, false, false])
  })

  it('labels, exports and files in a case the open directory as a search, and says the type root is approximate', async () => {
    stack({ tree: { '': [dir(['pdf'], 2, { has_children: true, query: 'has:pdf', query_exact: false })], pdf: [] } })
    const { w } = await place({ v: 'files', root: 'type', path: 'pdf', fq: 'attachment:invoice' })
    expect(w.find('.bulk .what').text()).toBe('Acts on all 2 files of PDFs and below')
    expect(w.text()).toContain('Approximate: this selects every message with a file of this kind.')
    await click(w, 'Label these…')
    await click(w, 'Export these…')
    await click(w, 'Add to a case…')
    const want = { label: 'the messages that carry the files of PDFs and below', selection: { query: '(attachment:invoice) has:pdf has:attachment' } }
    expect(w.emitted('label')).toEqual([[want]])
    expect(w.emitted('export')).toEqual([[want]])
    expect(w.emitted('case')).toEqual([[want]])
  })

  it('acts on the files that are chosen, as their messages', async () => {
    stack()
    const { w } = await place({ v: 'files', path: 'Clients' })
    await w.findAll('[role="option"]')[0]!.trigger('click', { ctrlKey: true })
    await w.findAll('[role="option"]')[1]!.trigger('click', { ctrlKey: true })
    expect(w.find('.bulk .what').text()).toBe('Acts on 2 files chosen')
    await click(w, 'Label these…')
    expect(w.emitted('label')![0]![0]).toMatchObject({ selection: { ids: [1, 2] } })
  })

  it('shows the notice of the last bulk action, with its Undo', async () => {
    stack()
    const { w } = await place({ v: 'files' }, { note: { text: 'Tagged 3 messages “X”.', id: 9 } })
    expect(w.find('.notice').text()).toContain('Tagged 3 messages “X”.')
    await click(w, 'Undo')
    expect(w.emitted('undo')).toHaveLength(1)
  })

  it('asks for the guide from a link in the place', async () => {
    stack()
    const { w } = await place()
    await click(w, 'Files help')
    await click(w, 'Search help')
    expect(w.emitted('help')).toEqual([['files'], ['search']])
  })

  it('reads the tree again when asked (after a label changed)', async () => {
    const calls = stack()
    const { w } = await place()
    const before = calls.filter((c) => c.startsWith('/files/dirs')).length
    await (w.vm as unknown as { refresh: () => Promise<void> }).refresh()
    expect(calls.filter((c) => c.startsWith('/files/dirs')).length).toBeGreaterThan(before)
  })

  it('switches the root with ] and [, and takes / to the scope box, Esc to clear the choice and then the scope', async () => {
    stack()
    const { w, router } = await place({ v: 'files', fq: 'ext:pdf' })
    const press = async (key: string) => {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
      await flushPromises()
    }
    await press(']')
    expect(router.currentRoute.value.query.root).toBe('person')
    await press('[')
    await press('[')
    expect(router.currentRoute.value.query.root).toBe('type')
    await press('/')
    expect(document.activeElement).toBe(w.find('input[type="search"]').element)
    ;(document.activeElement as HTMLElement).blur()
    await w.findAll('[role="option"]')[0]!.trigger('click', { ctrlKey: true })
    expect(w.find('.bulk .what').text()).toContain('chosen')
    await press('Escape')
    expect(w.find('.bulk .what').text()).not.toContain('chosen')
    expect(w.find('.pill').exists()).toBe(true)
    await press('Escape')
    expect(w.find('.pill').exists()).toBe(false)
    w.unmount()
  })

  it('leaves the keys alone while a field or a dialog has them', async () => {
    stack()
    const { w, router } = await place()
    const input = w.find('input[type="search"]').element as HTMLInputElement
    input.focus()
    input.dispatchEvent(new KeyboardEvent('keydown', { key: ']', bubbles: true }))
    await flushPromises()
    expect(router.currentRoute.value.query.root).toBeUndefined()
    w.unmount()
  })

  it('offers one pane at a time on a phone: the panes buttons pick, and a file opens the preview', async () => {
    stack()
    const { w } = await place()
    const nav = w.find('nav[aria-label="Panes"]')
    expect(nav.findAll('button').map((b) => b.text())).toEqual(['Directories', 'Files', 'Preview'])
    expect(w.find('.panes').attributes('data-pane')).toBe('files')
    await nav.findAll('button')[0]!.trigger('click')
    expect(w.find('.panes').attributes('data-pane')).toBe('tree')
    await nav.findAll('button')[1]!.trigger('click')
    await w.findAll('[role="option"]')[0]!.trigger('click')
    expect(w.find('.panes').attributes('data-pane')).toBe('preview')
  })

  it('uses the colours of the theme only', async () => {
    stack()
    const { w } = await place()
    expect(w.html()).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i)
  })
})
