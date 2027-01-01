import { mount } from '@vue/test-utils'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import LiveExportDialog from './LiveExportDialog.vue'
import { EXPORT_FORMATS, type useExports } from '@/composables/useExports'

beforeAll(() => {
  // jsdom has no modal dialogs.
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute('open')
  }
})

function open() {
  const create = vi.fn().mockResolvedValue({ id: 1 })
  const exports = { create, error: ref(null), clearError: vi.fn() } as unknown as ReturnType<typeof useExports>
  const wrapper = mount(LiveExportDialog, { props: { exports }, attachTo: document.body })
  ;(wrapper.vm as unknown as { show: (t: unknown) => void }).show({ label: 'the 3 messages that match this search', selection: { query: 'invoice' } })
  return { wrapper, create }
}

describe('the export dialog', () => {
  it('offers every format as a radio button with its description, and only the attachments zip has a layout', async () => {
    const { wrapper } = open()
    const radios = wrapper.findAll('input[name="format"]')
    expect(radios.map((r) => r.attributes('value'))).toEqual(EXPORT_FORMATS.map((f) => f.id))
    expect(wrapper.text()).toContain('Maildir folders in a ZIP')
    expect(wrapper.text()).toContain('It is not a picture of the original')
    expect(wrapper.find('input[name="layout"]').exists()).toBe(false)
    await wrapper.find('input[value="attachments-zip"]').setValue(true)
    const layouts = wrapper.findAll('input[name="layout"]')
    expect(layouts.map((r) => r.attributes('value'))).toEqual(['flat', 'by-message'])
    expect(wrapper.find('fieldset.layout legend').text()).toBe('Layout of the zip')
    wrapper.unmount()
  })

  it('starts an attachments export with the chosen layout, and any other format without options', async () => {
    const { wrapper, create } = open()
    await wrapper.find('input[value="attachments-zip"]').setValue(true)
    await wrapper.find('input[value="by-message"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    expect(create).toHaveBeenLastCalledWith({ query: 'invoice' }, 'attachments-zip', { layout: 'by-message' })
    await wrapper.find('input[value="pdf"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    expect(create).toHaveBeenLastCalledWith({ query: 'invoice' }, 'pdf', undefined)
    wrapper.unmount()
  })
})
