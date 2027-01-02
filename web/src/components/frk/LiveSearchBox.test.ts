import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import LiveSearchBox from './LiveSearchBox.vue'

const box = (error: string | null) => mount(LiveSearchBox, { props: { modelValue: 'from:', error, busy: false } })

describe('the search box', () => {
  it('offers the search help next to the reason a search was refused', async () => {
    const w = box('the field from needs a value after the colon (character 1)')
    const alert = w.get('[role="alert"]')
    expect(alert.text()).toContain('the field from needs a value after the colon')
    const link = alert.get('button')
    expect(link.text()).toBe('Search help')
    await link.trigger('click')
    expect(w.emitted('help')).toHaveLength(1)
  })

  it('has no help link when nothing was refused', () => {
    expect(box(null).find('button.helplink').exists()).toBe(false)
  })
})
