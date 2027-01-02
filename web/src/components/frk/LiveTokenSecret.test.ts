import { mount } from '@vue/test-utils'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import LiveTokenSecret from './LiveTokenSecret.vue'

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

type Exposed = { show: (t: { name: string; secret: string; url: string; rotated: boolean }) => Promise<void> }
async function open(clipboard: () => Promise<void> = async () => {}) {
  const writeText = vi.fn(clipboard)
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  const w = mount(LiveTokenSecret, { attachTo: document.body })
  await (w.vm as unknown as Exposed).show({ name: 'Laptop', secret: 'frk_pat_sssss', url: 'https://app.test/mcp', rotated: false })
  return { w, writeText }
}

describe('the secret of a token', () => {
  it('is shown with the warning that it cannot be shown again, and three ready-made settings that hold it', async () => {
    const { w } = await open()
    expect(w.find('dialog').attributes('open')).toBeDefined()
    expect(w.text()).toContain('This is the only time the secret is shown.')
    const pres = w.findAll('pre').map((p) => p.text())
    expect(pres).toHaveLength(4)
    expect(pres[0]).toBe('frk_pat_sssss')
    expect(JSON.parse(pres[1]!).mcpServers.franking).toEqual({ type: 'http', url: 'https://app.test/mcp', headers: { Authorization: 'Bearer frk_pat_sssss' } })
    expect(pres[2]).toBe('claude mcp add --transport http franking https://app.test/mcp --header "Authorization: Bearer frk_pat_sssss"')
    expect(pres[3]).toContain('tools/list')
    w.unmount()
  })

  it('copies what is asked for, and says so in a live region', async () => {
    const { w, writeText } = await open()
    await w.findAll('button').find((b) => b.text().startsWith('Copy') && b.text().includes('claude code'))!.trigger('click')
    await Promise.resolve()
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('claude mcp add'))
    expect(w.find('[role="status"]').text()).toBe('Copied')
    w.unmount()
  })

  it('says so when the browser will not copy', async () => {
    const { w } = await open(() => Promise.reject(new Error('denied')))
    await w.find('button.small').trigger('click')
    await Promise.resolve()
    await Promise.resolve()
    expect(w.find('[role="status"]').text()).toContain('did not allow copying')
    w.unmount()
  })

  it('warns once before it is closed without a copy, and is empty once it is closed', async () => {
    const { w } = await open()
    const done = () => w.findAll('button').find((b) => b.text() === 'Close')!
    await done().trigger('click')
    expect(w.find('dialog').attributes('open')).toBeDefined()
    expect(w.find('[role="status"]').text()).toContain('You have not copied the secret')
    await done().trigger('click')
    expect(w.find('dialog').attributes('open')).toBeUndefined()
    expect(w.emitted('closed')).toHaveLength(1)
    expect(w.html()).not.toContain('frk_pat_sssss')
    w.unmount()
  })

  it('closes at once after a copy', async () => {
    const { w } = await open()
    await w.find('button.small').trigger('click')
    await Promise.resolve()
    await w.findAll('button').find((b) => b.text() === 'Done')!.trigger('click')
    expect(w.find('dialog').attributes('open')).toBeUndefined()
    expect(w.html()).not.toContain('frk_pat_sssss')
    w.unmount()
  })
})
