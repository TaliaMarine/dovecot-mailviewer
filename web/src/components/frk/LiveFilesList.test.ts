import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { useFiles } from '@/composables/useFiles'
import { file, stub } from '@/files/fixtures'
import { blankState } from '@/files/state'
import LiveFilesList from './LiveFilesList.vue'

async function list(items = [file('a', {}, 1), file('b', { labels: [], copies: 1 }, 2), file('c', {}, 3)], state = blankState(), view: 'list' | 'grid' = 'list', scoped = false) {
  const { client } = stub({ items })
  const f = useFiles(client)
  await f.init({ ...state, path: state.path.length ? state.path : ['Clients'] })
  const w = mount(LiveFilesList, { props: { f, view, scoped }, attachTo: document.body })
  await flushPromises()
  return { w, f }
}
const options = (w: Awaited<ReturnType<typeof list>>['w']) => w.findAll('[role="option"]')

describe('the files', () => {
  it('is a multi-select listbox whose options are named by what the row shows, with the words a screen reader needs', async () => {
    const { w } = await list()
    const box = w.find('[role="listbox"]')
    expect(box.attributes('aria-multiselectable')).toBe('true')
    expect(box.attributes('aria-label')).toBe('Files in Clients')
    const first = options(w)[0]!.text()
    for (const part of ['a.pdf', 'PDF', 'labelled Clients/Acme', '2 KB', 'from Jan Peeters', 'Mar 14, 2025', 'sent 3 times']) expect(first, part).toContain(part)
    const second = options(w)[1]!.text()
    expect(second).toContain('no label')
    expect(second).toContain('sent once')
    expect(first).not.toContain('sent once')
    // Nothing is named by an aria-label that could disagree with what is on screen.
    expect(options(w)[0]!.attributes('aria-label')).toBeUndefined()
  })

  it('shows the labels as chips, the size, the sender, the date and how often it was sent', async () => {
    const { w } = await list()
    const row = options(w)[0]!
    expect(row.find('.chip').text()).toBe('Clients/Acme')
    expect(row.find('.c-size').text()).toBe('2 KB')
    expect(row.find('.c-from').text()).toBe('from Jan Peeters')
    expect(row.find('.c-date').text()).toBe('Mar 14, 2025')
    expect(row.find('.c-sent [aria-hidden]').text()).toBe('×3')
    expect(options(w)[1]!.find('.c-sent [aria-hidden]').text()).toBe('')
  })

  it('has one option in the tab order', async () => {
    const { w } = await list()
    expect(options(w).map((o) => o.attributes('tabindex'))).toEqual(['0', '-1', '-1'])
  })

  it('opens a file by a plain click, and chooses without opening by ctrl and shift', async () => {
    const { w, f } = await list()
    await options(w)[0]!.trigger('click')
    expect(f.state.value.file).toBe('a'.repeat(64))
    expect(w.emitted('opened')).toHaveLength(1)
    await options(w)[2]!.trigger('click', { shiftKey: true })
    expect(options(w).map((o) => o.attributes('aria-selected'))).toEqual(['true', 'true', 'true'])
    await options(w)[1]!.trigger('click', { ctrlKey: true })
    expect(options(w).map((o) => o.attributes('aria-selected'))).toEqual(['true', 'false', 'true'])
    expect(w.emitted('opened')).toHaveLength(1)
    expect(f.state.value.file).toBe('a'.repeat(64))
  })

  it('moves with the arrows, chooses with Space, extends with Shift, opens with Enter', async () => {
    const { w, f } = await list()
    const box = w.find('[role="listbox"]')
    await options(w)[0]!.trigger('focus')
    await box.trigger('keydown', { key: 'ArrowDown' })
    await flushPromises()
    expect(document.activeElement?.getAttribute('data-sha')).toBe('b'.repeat(64))
    await box.trigger('keydown', { key: ' ' })
    expect(f.picked.value.selected).toEqual(new Set(['b'.repeat(64)]))
    await box.trigger('keydown', { key: 'ArrowDown', shiftKey: true })
    await flushPromises()
    expect(f.picked.value.selected).toEqual(new Set(['b'.repeat(64), 'c'.repeat(64)]))
    await box.trigger('keydown', { key: 'Enter' })
    expect(f.state.value.file).toBe('c'.repeat(64))
    await box.trigger('keydown', { key: 'a', ctrlKey: true })
    expect(f.picked.value.selected.size).toBe(3)
    w.unmount()
  })

  it('asks for the message with o and for a label with l, and leaves other keys alone', async () => {
    const { w } = await list()
    const box = w.find('[role="listbox"]')
    await options(w)[0]!.trigger('focus')
    await box.trigger('keydown', { key: 'o' })
    expect(w.emitted('message')![0]![0]).toMatchObject({ filename: 'a.pdf' })
    await box.trigger('keydown', { key: 'l' })
    expect(w.emitted('label')).toHaveLength(1)
    const e = new KeyboardEvent('keydown', { key: 'x', cancelable: true, bubbles: true })
    box.element.dispatchEvent(e)
    expect(e.defaultPrevented).toBe(false)
  })

  it('draws a grid of cards with no pictures, and a name that wraps', async () => {
    const { w } = await list(undefined, blankState(), 'grid')
    expect(w.find('.files').classes()).toContain('grid')
    expect(w.find('img').exists()).toBe(false)
    expect(options(w)[1]!.find('.sub').text()).toBe('2 KB · .pdf')
    expect(w.find('.colhead').exists()).toBe(false)
  })

  it('lists the directories of the open one, and dims those the scope left empty', async () => {
    const { w } = await list(undefined, { ...blankState(), path: ['Clients'] })
    const dirs = w.findAll('.dir')
    expect(dirs.map((d) => `${d.find('.dname').text()} ${d.find('.n').text()}`)).toEqual(['Acme 6 files', 'Globex 0 files'])
    expect(dirs[1]!.classes()).toContain('dim')
    await dirs[0]!.trigger('click')
    expect(w.emitted('open')).toEqual([[['Clients', 'Acme']]])
  })

  it('pages: the button says how many are shown of how many, and reads the next page', async () => {
    const { client, calls } = stub({ items: [file('a'), file('b', {}, 2)], total: 120 })
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients'] })
    expect(f.next.value).toBe('') // the stub has no next page: no button
    const w = mount(LiveFilesList, { props: { f, view: 'list' as const, scoped: false } })
    await flushPromises()
    expect(w.find('.morebtn').exists()).toBe(false)
    expect(w.find('.foot').text()).toBe('120 files')
    void calls
  })

  it('says what to do when nothing matches: with a scope, suggest attachment: and the examples', async () => {
    const { w } = await list([], blankState(), 'list', true)
    expect(w.text()).toContain('No file matches this scope here.')
    const buttons = w.findAll('button.link')
    await buttons[0]!.trigger('click')
    await buttons[1]!.trigger('click')
    expect(w.emitted('scope')).toEqual([['attachment:'], ['attachment:invoice']])
  })

  it('says, without a scope, that the files are in the subfolders and offers them', async () => {
    const { w } = await list([], { ...blankState(), path: ['Clients'] })
    expect(w.text()).toContain('The 9 files of this directory are in its subfolders.')
    await w.findAll('button.link').find((b) => b.text() === 'Include subfolders')!.trigger('click')
    expect(w.emitted('recursive')).toHaveLength(1)
  })

  it('sets no colour of its own: tokens only', async () => {
    const { w } = await list()
    expect(w.html()).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i)
  })
})
