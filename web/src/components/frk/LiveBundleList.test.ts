import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import LiveBundleList from './LiveBundleList.vue'
import type { BundleEntry } from '@/composables/useBundles'

const entry = (name: BundleEntry['name'], label: string, count: number, automatic = true): BundleEntry => ({ name, label, about: `About ${label}.`, count, automatic })
const bundles = [entry('human', 'Human', 1204), entry('newsletters', 'Newsletters', 214), entry('receipts', 'Receipts and invoices', 1), entry('personal', 'Personal', 0, false)]

describe('the bundles in the sidebar', () => {
  it('lists each bundle with its count, and keeps Personal off until mail is in it', () => {
    const w = mount(LiveBundleList, { props: { bundles, pending: 0, query: '' } })
    const rows = w.findAll('button.open')
    expect(rows.map((r) => r.find('.name').text())).toEqual(['Human', 'Newsletters', 'Receipts and invoices'])
    expect(rows[0]!.find('.n').text()).toBe('1,204')
    expect(rows[2]!.find('.n').attributes('aria-label')).toBe('1 message')
    expect(w.text()).not.toContain('Personal')
  })

  it('lists Personal once a correction has put mail there', () => {
    const w = mount(LiveBundleList, { props: { bundles: [entry('human', 'Human', 1204), entry('personal', 'Personal', 3, false)], pending: 0, query: '' } })
    expect(w.findAll('button.open').map((r) => r.find('.name').text())).toEqual(['Human', 'Personal'])
  })

  it('searches for the bundle when it is chosen, and marks the one that is searched', async () => {
    const w = mount(LiveBundleList, { props: { bundles, pending: 0, query: 'bundle:newsletters' } })
    const rows = w.findAll('button.open')
    expect(rows.map((r) => r.attributes('aria-current'))).toEqual([undefined, 'true', undefined])
    await rows[2]!.trigger('click')
    expect(w.emitted('open')).toEqual([['receipts']])
  })

  it('says how many messages are still being sorted, in words', () => {
    expect(mount(LiveBundleList, { props: { bundles, pending: 0, query: '' } }).find('.note').exists()).toBe(false)
    expect(mount(LiveBundleList, { props: { bundles, pending: 1, query: '' } }).find('.note').text()).toBe('1 message is still being sorted.')
    expect(mount(LiveBundleList, { props: { bundles, pending: 2500, query: '' } }).find('.note').text()).toBe('2,500 messages are still being sorted.')
  })

  it('shows nothing before the list is read', () => {
    expect(mount(LiveBundleList, { props: { bundles: [], pending: 0, query: '' } }).find('nav').exists()).toBe(false)
  })
})
