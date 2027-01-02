import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { useFiles } from '@/composables/useFiles'
import { file, stub } from '@/files/fixtures'
import { blankState } from '@/files/state'
import LiveFilesPreview from './LiveFilesPreview.vue'

async function pane(f0 = file('a', {}, 5), state = {}) {
  const { client } = stub({ items: [f0] })
  const f = useFiles(client)
  await f.init({ ...blankState(), path: ['Clients'], file: f0.sha256, ...state })
  const w = mount(LiveFilesPreview, { props: { f }, global: { stubs: { LiveFilePreview: { props: ['messageId', 'index', 'filename', 'mime', 'size'], template: '<div class="stub">{{ messageId }} {{ index }} {{ filename }} {{ mime }} {{ size }}</div>' } } } })
  await flushPromises()
  return { w, f }
}
const btn = (w: Awaited<ReturnType<typeof pane>>['w'], name: string) => w.findAll('button').find((b) => b.text().startsWith(name))!

describe('the open file', () => {
  it('shows the file with the message that carried it: subject, sender, date, folder, labels, copies', async () => {
    const { w } = await pane()
    expect(w.find('.stub').text()).toBe('msg_5 0 a.pdf application/pdf 2048')
    const ctx = w.find('[aria-label="Where this file came from"]')
    expect(ctx.find('h2').text()).toBe('Re: Ghent renovation')
    expect(ctx.text()).toContain('Jan Peeters <jan@acme.be>')
    expect(ctx.text()).toContain('March 14, 2025')
    expect(ctx.text()).toContain('INBOX')
    expect(ctx.findAll('.chip').map((c) => c.text())).toEqual(['Clients/Acme'])
    expect(ctx.text()).toContain('also sent in 2 other messages')
  })

  it('goes to the message, the conversation, a label and a case', async () => {
    const { w } = await pane()
    await btn(w, 'Show message').trigger('click')
    await btn(w, 'Show conversation').trigger('click')
    await btn(w, 'Label').trigger('click')
    await btn(w, 'Add to a case').trigger('click')
    expect(w.emitted('message')).toEqual([['msg_5']])
    expect(w.emitted('thread')).toEqual([[7]])
    expect(w.emitted('label')![0]![0]).toMatchObject({ filename: 'a.pdf' })
    expect(w.emitted('case')![0]![0]).toMatchObject({ filename: 'a.pdf' })
  })

  it('says where else the file sits, and opens that place', async () => {
    const { w } = await pane()
    await btn(w, 'Show in folder').trigger('click')
    const places = w.find('ul[aria-label="Where this file sits"]')
    expect(places.findAll('button').map((b) => b.text())).toEqual(['Labels: Clients / Acme', 'Folders: INBOX'])
    await places.findAll('button')[1]!.trigger('click')
    expect(w.emitted('place')).toEqual([[{ root: 'folder', path: ['INBOX'] }]])
  })

  it('goes straight there when the file has only one place', async () => {
    const { w } = await pane(file('a', { paths: [{ root: 'folder', path: ['INBOX'] }] }, 5))
    await btn(w, 'Show in folder').trigger('click')
    expect(w.emitted('place')).toEqual([[{ root: 'folder', path: ['INBOX'] }]])
    expect(w.find('ul[aria-label="Where this file sits"]').exists()).toBe(false)
  })

  it('says once for a file that was sent once, and asks for no list', async () => {
    const { w } = await pane(file('a', { copies: 1, labels: [] }, 5))
    expect(w.text()).toContain('once')
    expect(w.text()).toContain('none yet')
    expect(w.text()).not.toContain('List them')
  })

  it('lists the other messages that carried it, and shows each', async () => {
    const { w, f } = await pane()
    await btn(w, 'List them').trigger('click')
    await flushPromises()
    expect(f.carriersOf.value).toBe('a'.repeat(64))
    await btn(w, 'Hide them').trigger('click')
    expect(f.carriersOf.value).toBe('')
  })

  it('cannot show or download a file whose message is gone from the server', async () => {
    const gone = file('a', {}, 5)
    gone.latest = { ...gone.latest, message_id: undefined }
    const { w } = await pane(gone)
    expect(w.find('.stub').exists()).toBe(false)
    expect(w.text()).toContain('No copy of the message is left on the mail server')
    expect((btn(w, 'Show message').element as HTMLButtonElement).disabled).toBe(true)
  })

  it('says to choose a file when none is open, and what happened to one that is not in the list any more', async () => {
    const { w, f } = await pane(file('a'), { file: '' })
    expect(w.text()).toContain('Choose a file to see it here')
    const ghost = await pane(file('a'), { file: 'f'.repeat(64) })
    expect(ghost.f.openMissing.value).toBe(true)
    expect(ghost.w.text()).toContain('not in this directory for this scope any more')
    await ghost.w.findAll('button').find((b) => b.text() === 'Clear the scope')!.trigger('click')
    expect(ghost.w.emitted('scope')).toHaveLength(1)
    void f
  })
})
