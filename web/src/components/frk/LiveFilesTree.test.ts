import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { useFiles } from '@/composables/useFiles'
import { dir, stub } from '@/files/fixtures'
import { blankState, type FileDir } from '@/files/state'
import LiveFilesTree from './LiveFilesTree.vue'

async function tree(state = blankState(), dirs?: Record<string, FileDir[]>) {
  const { client, calls } = stub({ tree: dirs })
  const f = useFiles(client)
  await f.init(state)
  const w = mount(LiveFilesTree, { props: { f }, attachTo: document.body })
  await flushPromises()
  return { w, f, calls }
}
const items = (w: Awaited<ReturnType<typeof tree>>['w']) => w.findAll('[role="treeitem"]')

describe('the tree', () => {
  it('is an ARIA tree whose items say their level, place, state and count', async () => {
    const { w } = await tree({ ...blankState(), path: ['Clients'] })
    expect(w.find('[role="tree"]').attributes('aria-label')).toBe('Labels directories')
    const clients = items(w)[0]!
    expect(clients.attributes()).toMatchObject({ 'aria-level': '1', 'aria-setsize': '3', 'aria-posinset': '1', 'aria-expanded': 'true', 'aria-selected': 'true' })
    expect(clients.attributes('aria-label')).toBe('Clients, 9 files, open')
    const globex = items(w).find((i) => i.attributes('aria-label')?.startsWith('Globex'))!
    expect(globex.attributes('aria-level')).toBe('2')
    expect(globex.attributes('aria-label')).toBe('Globex, no files in this scope')
    expect(globex.classes()).toContain('dim')
    expect(globex.attributes('aria-expanded')).toBeUndefined()
    // The pseudo directory comes last, apart.
    expect(items(w).at(-1)!.classes()).toContain('pseudo')
  })

  it('has one row in the tab order, the open directory, and moves it with the arrows', async () => {
    const { w } = await tree({ ...blankState(), path: ['Clients'] })
    expect(items(w).filter((i) => i.attributes('tabindex') === '0').map((i) => i.attributes('aria-label'))).toEqual(['Clients, 9 files, open'])
    await items(w)[0]!.trigger('keydown', { key: 'ArrowDown' })
    await flushPromises()
    expect(document.activeElement?.getAttribute('aria-label')).toMatch(/^Acme/)
    expect(items(w).filter((i) => i.attributes('tabindex') === '0')).toHaveLength(1)
    w.unmount()
  })

  it('opens and closes with Right and Left, and opens a directory with Enter', async () => {
    const { w, f } = await tree()
    const [clients] = items(w)
    await clients!.trigger('keydown', { key: 'ArrowRight' })
    await flushPromises()
    expect(f.rows.value.map((r) => r.dir.name)).toContain('Acme')
    await clients!.trigger('keydown', { key: 'ArrowLeft' })
    expect(f.rows.value.map((r) => r.dir.name)).not.toContain('Acme')
    await clients!.trigger('keydown', { key: 'Enter' })
    expect(w.emitted('open')).toEqual([[['Clients']]])
    await clients!.trigger('keydown', { key: 'l' }) // not the tree's key
    expect(w.emitted('open')).toHaveLength(1)
  })

  it('opens a directory by a click, and opens it in the tree too', async () => {
    const { w, f } = await tree()
    await items(w)[0]!.trigger('click')
    await flushPromises()
    expect(w.emitted('open')![0]).toEqual([['Clients']])
    expect(f.expanded.value.has('clients')).toBe(true)
  })

  it('switches the root by a button that says which is on', async () => {
    const { w } = await tree()
    const roots = w.find('[role="group"]').findAll('button')
    expect(roots.map((b) => b.text())).toEqual(['Labels', 'People', 'Folders', 'Dates', 'Types'])
    expect(roots[0]!.attributes('aria-pressed')).toBe('true')
    await roots[4]!.trigger('click')
    expect(w.emitted('root')).toEqual([['type']])
  })

  it('says the label tree is empty, and points to the guide that fills it', async () => {
    const { w } = await tree(blankState(), { '': [dir(['(no label)'], 3, { pseudo: true })] })
    expect(w.text()).toContain('The label tree is empty: ask an AI to label mail, or tag mail yourself.')
    await w.findAll('button').find((b) => b.text() === 'How an AI fills it')!.trigger('click')
    expect(w.emitted('help')).toEqual([['ai-agents']])
  })

  it('does not say it for a tree that has labels', async () => {
    const { w } = await tree()
    expect(w.text()).not.toContain('The label tree is empty')
  })

  it('shows a month in words and a kind of file in plural', async () => {
    const { client } = stub({ tree: { '': [dir(['pdf'], 3, { has_children: true })], pdf: [dir(['pdf', 'pdf'], 3)] } })
    const f = useFiles(client)
    await f.init({ ...blankState(), root: 'type', path: ['pdf'] })
    const w = mount(LiveFilesTree, { props: { f } })
    await flushPromises()
    expect(items(w).map((i) => i.attributes('aria-label'))).toEqual(['PDFs, 3 files, open', '.pdf, 3 files'])
  })
})
