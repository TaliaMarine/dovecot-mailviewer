import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const calls: { method: string; path: string; body?: unknown }[] = []
let current: Record<string, unknown> | null = null

vi.mock('@/api/client', () => {
  const answer = async (method: string, path: string, opts: { params?: { path?: Record<string, string> }; body?: unknown }) => {
    calls.push({ method, path: `${path}|${JSON.stringify(opts?.params?.path ?? {})}`, body: opts?.body })
    const ok = (data: unknown) => ({ data, response: new Response(null, { status: 200 }) })
    if (method === 'GET') return current ? ok(current) : { error: {}, response: new Response(null, { status: 404 }) }
    const sender = opts.params?.path?.sender
    if (method === 'PUT') {
      current = { ...current, bundle: (opts.body as { bundle: string }).bundle, label: 'Human', source: 'override', confidence: 1, why: [], overridden: true }
      return ok({ sender, bundle: 'human', matched: 5, changed: 4 })
    }
    current = { ...current, bundle: 'newsletters', label: 'Newsletters', source: 'rules', confidence: 0.95, why: ['List-Unsubscribe header'], overridden: false }
    return ok({ sender, bundle: 'newsletters', matched: 5, changed: 5 })
  }
  return { api: { GET: (p: string, o: never) => answer('GET', p, o), PUT: (p: string, o: never) => answer('PUT', p, o), DELETE: (p: string, o: never) => answer('DELETE', p, o) } }
})

import LiveBundleInfo from './LiveBundleInfo.vue'

const list = [{ name: 'human', label: 'Human' }, { name: 'newsletters', label: 'Newsletters' }]
const base = { bundle: 'newsletters', label: 'Newsletters', confidence: 0.95, why: ['List-Unsubscribe header', 'you never replied to this sender'], source: 'rules', sender: 'news@shop.example', overridden: false, scored_at: 'x' }

beforeEach(() => {
  calls.length = 0
  current = { ...base }
})

describe('the bundle in the reader', () => {
  it('says the bundle, how sure the rules are, and why, in words', async () => {
    const w = mount(LiveBundleInfo, { props: { messageId: 'm1', bundles: list } })
    await flushPromises()
    expect(w.find('.line').text()).toBe('Bundle Newsletters, sure: 95% · List-Unsubscribe header, you never replied to this sender')
  })

  it('says when the rules are not sure', async () => {
    current = { ...base, bundle: 'human', label: 'Human', confidence: 0.42, why: ['no list or automatic headers'] }
    const w = mount(LiveBundleInfo, { props: { messageId: 'm1', bundles: list } })
    await flushPromises()
    expect(w.find('.line').text()).toContain('not sure: 42%')
  })

  it('shows nothing for a message that has no bundle yet', async () => {
    current = null
    const w = mount(LiveBundleInfo, { props: { messageId: 'm1', bundles: list } })
    await flushPromises()
    expect(w.find('section').exists()).toBe(false)
  })

  it('corrects the sender from a labelled choice, and says how many messages changed', async () => {
    const w = mount(LiveBundleInfo, { props: { messageId: 'm1', bundles: list } })
    await flushPromises()
    await w.find('button.act').trigger('click')
    expect(w.find('label[for="bundle-choice"]').text()).toBe('All mail from news@shop.example is')
    await w.find('select').setValue('human')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(calls.find((c) => c.method === 'PUT')).toMatchObject({ path: expect.stringContaining('news@shop.example'), body: { bundle: 'human' } })
    expect(w.find('.status').text()).toBe('Mail from news@shop.example is in Human. 4 messages changed.')
    expect(w.emitted('changed')).toHaveLength(1)
    // After a correction the reader says it is the person's own word, and offers to go back.
    expect(w.find('.line').text()).toContain('as you said for news@shop.example')
    const back = w.findAll('button.act').find((b) => b.text() === 'Let the rules decide again')
    expect(back).toBeTruthy()
    await back!.trigger('click')
    await flushPromises()
    expect(calls.some((c) => c.method === 'DELETE')).toBe(true)
    expect(w.find('.status').text()).toContain('The correction for news@shop.example is gone. 5 messages changed.')
    expect(w.emitted('changed')).toHaveLength(2)
  })

  it('closes the correction with Escape and cancel, without asking the server anything', async () => {
    const w = mount(LiveBundleInfo, { props: { messageId: 'm1', bundles: list } })
    await flushPromises()
    await w.find('button.act').trigger('click')
    await w.find('form').trigger('keydown', { key: 'Escape' })
    expect(w.find('form').exists()).toBe(false)
    expect(calls.filter((c) => c.method !== 'GET')).toHaveLength(0)
  })
})
