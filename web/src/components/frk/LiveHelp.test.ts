import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import LiveHelp from './LiveHelp.vue'
import { makePages, pages as realPages } from '@/help/pages'

beforeAll(() => {
  // jsdom has no modal dialogs.
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute('open')
    this.dispatchEvent(new Event('close'))
  }
})
afterEach(() => {
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

const pages = makePages({
  '/h/getting-started.md': '# Getting started\n\n> What it is.\n\n## Tour\n\nSee [the search guide](search.md) and [errors](search.md#errors) and [up](#tour).\n',
  '/h/search.md': [
    '# The search language',
    '',
    '> Every word and field.',
    '',
    '## Basics',
    '',
    'Words are found **anywhere**. Search for invoices.',
    '',
    '```query',
    'from:acme has:attachment',
    '-in:sent budget',
    '```',
    '',
    '```query-error',
    'from:',
    '```',
    '',
    '```text',
    'a system prompt to copy',
    '```',
    '',
    '| Field | Finds |',
    '|---|---|',
    '| `from:` | the sender |',
    '',
    '## Errors',
    '',
    'Something to read.',
  ].join('\n'),
  '/h/troubleshooting.md': '# Troubleshooting\n\n> When it goes wrong.\n\n## Nothing found\n\nCheck the folder.\n',
})

async function shown(id?: string, anchor = '') {
  const wrapper = mount(LiveHelp, { props: { pages }, attachTo: document.body })
  await wrapper.vm.show(id, anchor)
  await flushPromises()
  return wrapper
}

describe('Help', () => {
  it('opens as a dialog with an index of the pages, each with its summary, and the first page', async () => {
    const w = await shown()
    const dialog = w.get('dialog')
    expect(dialog.attributes('open')).toBeDefined()
    expect(dialog.attributes('aria-labelledby')).toBe(w.get('h2').attributes('id'))
    expect(w.get('h2').text()).toBe('Help')
    const entries = w.findAll('nav[aria-label="Help pages"] button.entry')
    expect(entries.map((e) => e.find('.name').text())).toEqual(['Getting started', 'The search language', 'Troubleshooting'])
    expect(entries[1]!.find('.about').text()).toBe('Every word and field.')
    expect(entries[0]!.attributes('aria-current')).toBe('page')
    expect(w.get('h3').text()).toBe('Getting started')
    expect(document.activeElement).toBe(w.get('h3').element)
    expect(w.emitted('page')).toEqual([['getting-started']])
  })

  it('opens at the page it is asked for, and at a section of it', async () => {
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    const w = await shown('search', 'errors')
    expect(w.get('h3').text()).toBe('The search language')
    expect(w.emitted('page')).toEqual([['search']])
    expect(scroll).toHaveBeenCalled()
    expect(document.activeElement?.id).toBe('help-errors')
  })

  it('falls back to the first page for a name that is no page', async () => {
    const w = await shown('nonsense')
    expect(w.get('h3').text()).toBe('Getting started')
  })

  it('goes to another page from the index, and tells its owner for the address', async () => {
    const w = await shown()
    await w.findAll('button.entry')[2]!.trigger('click')
    expect(w.get('h3').text()).toBe('Troubleshooting')
    expect(w.emitted('page')!.at(-1)).toEqual(['troubleshooting'])
    expect(w.findAll('button.entry')[2]!.attributes('aria-current')).toBe('page')
  })

  it('has a select of the pages for a narrow screen', async () => {
    const w = await shown()
    const select = w.get('select')
    expect(select.findAll('option').map((o) => o.text())).toEqual(['Getting started', 'The search language', 'Troubleshooting'])
    await select.setValue('troubleshooting')
    expect(w.get('h3').text()).toBe('Troubleshooting')
  })

  it('follows a link to another guide, to a section of one, and to a section of the page', async () => {
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    const w = await shown()
    const links = w.findAll('.doc a')
    expect(links.map((a) => a.attributes('href'))).toEqual(['?help=search', '?help=search', '#tour'])
    await links[2]!.trigger('click')
    expect(document.activeElement?.id).toBe('help-tour')
    await links[1]!.trigger('click')
    await flushPromises()
    expect(w.get('h3').text()).toBe('The search language')
    expect(document.activeElement?.id).toBe('help-errors')
    expect(w.emitted('page')!.at(-1)).toEqual(['search'])
  })

  it('closes with the button and says so', async () => {
    const w = await shown()
    await w.get('button[aria-label="Close Help"]').trigger('click')
    expect(w.get('dialog').attributes('open')).toBeUndefined()
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('shows a note of the page before and after', async () => {
    const w = await shown('search')
    const turn = w.get('nav[aria-label="Other pages"]')
    expect(turn.text()).toContain('Previous: Getting started')
    expect(turn.text()).toContain('Next: Troubleshooting')
    await turn.findAll('button')[1]!.trigger('click')
    expect(w.get('h3').text()).toBe('Troubleshooting')
  })

  it('reaches the keyboard list from the index', async () => {
    const w = mount(LiveHelp, { attachTo: document.body })
    await w.vm.show()
    await flushPromises()
    await w.get('nav[aria-label="Help pages"] .keys').trigger('click')
    await flushPromises()
    expect(w.get('h3').text()).toBe('Command palette and keyboard')
    expect(document.activeElement?.id).toBe('help-keyboard-shortcuts')
    expect(realPages.length).toBeGreaterThan(9)
  })
})

describe('the filter', () => {
  it('lists the pages that mention the words, with what it found, and marks the words on the page', async () => {
    const w = await shown('search')
    await w.get('input[type="search"]').setValue('INVOICES')
    const entries = w.findAll('nav[aria-label="Help pages"] button.entry')
    expect(entries.map((e) => e.find('.name').text())).toEqual(['The search language'])
    expect(entries[0]!.find('.about').text().toLowerCase()).toContain('invoices')
    expect(w.get('[role="status"]').text()).toBe('1 page mentions that.')
    expect(w.findAll('mark').map((m) => m.text().toLowerCase())).toEqual(['invoices'])
  })

  it('says so when nothing matches, and puts every page back when it is cleared', async () => {
    const w = await shown()
    const box = w.get('input[type="search"]')
    await box.setValue('zebra')
    expect(w.findAll('button.entry')).toHaveLength(0)
    expect(w.get('.nomatch').text()).toContain('No page mentions “zebra”')
    expect(w.get('[role="status"]').text()).toBe('No page mentions that.')
    await box.setValue('')
    expect(w.findAll('button.entry')).toHaveLength(3)
  })

  it('keeps the page being read on the phone select even when it does not match', async () => {
    const w = await shown('troubleshooting')
    await w.get('input[type="search"]').setValue('invoices')
    expect(w.get('select').findAll('option').map((o) => o.text())).toEqual(['Troubleshooting', 'The search language'])
  })

  it('does not break on characters that mean something in a pattern', async () => {
    const w = await shown('search')
    await w.get('input[type="search"]').setValue('from:')
    expect(w.findAll('button.entry').map((e) => e.find('.name').text())).toEqual(['The search language'])
    await w.get('input[type="search"]').setValue('(.*[')
    expect(w.findAll('button.entry')).toHaveLength(0)
  })
})

describe('examples', () => {
  it('give every search a Copy and a Try it, and every other block a Copy', async () => {
    const w = await shown('search')
    const rows = w.findAll('ul.examples li')
    expect(rows.map((r) => r.get('code').text())).toEqual(['from:acme has:attachment', '-in:sent budget', 'from:'])
    for (const r of rows) expect(r.findAll('button').map((b) => b.text().replace(/\s.*$/, ''))).toEqual(['Copy', 'Try'])
    expect(rows[0]!.findAll('button').map((b) => b.text())).toEqual(['Copy the search from:acme has:attachment', 'Try it the search from:acme has:attachment'])
    expect(w.findAll('ul.examples.refused li .bad').map((b) => b.text())).toEqual(['Refused'])
    const block = w.get('.codeblock')
    expect(block.get('pre').text()).toBe('a system prompt to copy')
    expect(block.findAll('button').map((b) => b.text().split(' ')[0])).toEqual(['Copy'])
  })

  it('copy what they show, and say so', async () => {
    const write = vi.fn(async () => undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText: write } })
    const w = await shown('search')
    await w.findAll('ul.examples li')[1]!.findAll('button')[0]!.trigger('click')
    await flushPromises()
    expect(write).toHaveBeenCalledWith('-in:sent budget')
    expect(w.findAll('ul.examples li')[1]!.findAll('button')[0]!.text()).toMatch(/^Copied/)
    await w.get('.codeblock button').trigger('click')
    expect(write).toHaveBeenLastCalledWith('a system prompt to copy')
  })

  it('say so when the browser does not allow copying', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(async () => Promise.reject(new Error('no'))) } })
    const w = await shown('search')
    await w.get('.codeblock button').trigger('click')
    await flushPromises()
    expect(w.get('.doc [role="status"]').text()).toContain('did not allow copying')
  })

  it('close Help and then run the search when Try it is pressed', async () => {
    const w = await shown('search')
    await w.findAll('ul.examples li')[0]!.findAll('button')[1]!.trigger('click')
    expect(w.get('dialog').attributes('open')).toBeUndefined()
    const events = w.emitted()
    expect(events.try).toEqual([['from:acme has:attachment']])
    // Help has closed by the time the search is asked for.
    expect(Object.keys(events).indexOf('close')).toBeLessThan(Object.keys(events).indexOf('try'))
  })
})

describe('hostile guides', () => {
  const hostile = makePages({
    '/h/evil.md': [
      '# <img src=x onerror=alert(1)>',
      '',
      '> <script>alert("summary")</script>',
      '',
      '## <b onmouseover=alert(1)>Heading</b>',
      '',
      '<script>alert(1)</script> and <iframe src="https://evil.example"></iframe>',
      '',
      '[click](javascript:alert(1)) [data](data:text/html,<script>alert(1)</script>) ![pixel](https://evil.example/p.gif)',
      '',
      '[fine](https://example.org/x) and [other](search.md)',
      '',
      '| <i>a</i> | b |',
      '|---|---|',
      '| <script>x</script> | `<img onerror=1>` |',
      '',
      '```text\n<script>alert(2)</script>\n```',
    ].join('\n'),
    '/h/search.md': '# Search\n\n> s\n',
  })

  it('show markup as the text it is, make no script, image or frame, and no link to anything but the web and the guides', async () => {
    const w = mount(LiveHelp, { props: { pages: hostile }, attachTo: document.body })
    await w.vm.show('evil')
    await flushPromises()
    const root = w.get('dialog').element
    expect(root.querySelector('script, iframe, img, object, embed, style[onload], [onerror], [onmouseover]')).toBeNull()
    expect(w.get('.ptitle').text()).toBe('<img src=x onerror=alert(1)>')
    expect(w.get('.summary').text()).toBe('<script>alert("summary")</script>')
    expect(w.text()).toContain('<script>alert(1)</script> and <iframe src="https://evil.example"></iframe>')
    expect(w.text()).toContain('click data pixel')
    expect(w.get('.codeblock pre').text()).toBe('<script>alert(2)</script>')
    const hrefs = w.findAll('.doc a').map((a) => a.attributes('href'))
    expect(hrefs).toEqual(['https://example.org/x', '?help=search'])
    expect(w.get('a[href="https://example.org/x"]').attributes('rel')).toBe('noopener noreferrer')
    expect(w.get('a[href="https://example.org/x"]').attributes('target')).toBe('_blank')
    // The markup was written out as text: the only '<script' in the page is escaped.
    expect(root.innerHTML).not.toContain('<script')
    expect(root.innerHTML).not.toContain('<iframe')
  })
})
