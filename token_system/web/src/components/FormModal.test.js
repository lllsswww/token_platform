import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import FormModal from './FormModal.vue'

let w
afterEach(() => {
  w?.unmount()
  w = null
  document.body.classList.remove('form-modal-open')
})

function mountModal(props) {
  w = mount(FormModal, {
    props,
    attachTo: document.body,
    slots: {
      default: '<input data-field />',
      footer: `<button type="button" data-cancel-slot>取消</button>`,
    },
  })
}

describe('FormModal', () => {
  it('closes a clean dialog without the draft guard', async () => {
    mountModal({ open: true, title: '新建客户', label: '客户资料', dirty: false })
    await flushPromises()
    expect(document.body.classList.contains('form-modal-open')).toBe(true)
    document.querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(w.emitted('close')).toHaveLength(1)
    expect(document.querySelector('[data-form-guard]')).toBeNull()
  })

  it('offers 保存草稿, 放弃 and 取消关闭 when the form changed', async () => {
    mountModal({ open: true, title: '新建客户', dirty: true, secretNote: true })
    await flushPromises()
    document.querySelector('[data-modal-close]').click()
    await flushPromises()
    const guard = document.querySelector('[data-form-guard]')
    expect(guard.textContent).toContain('保存草稿')
    expect(guard.textContent).toContain('放弃')
    expect(guard.textContent).toContain('取消关闭')
    expect(guard.textContent).toContain('密码和密钥不会写入草稿')
    document.querySelector('[data-guard-cancel]').click()
    await flushPromises()
    expect(w.emitted('stay')).toHaveLength(1)
    expect(w.emitted('close')).toBeUndefined()
    expect(document.querySelector('[data-form-modal]')).toBeTruthy()

    document.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-discard]').click()
    await flushPromises()
    expect(w.emitted('close')).toHaveLength(1)

    document.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-draft]').click()
    await flushPromises()
    expect(w.emitted('draft')).toHaveLength(1)
  })

  it('skips the guard for a read-only detail dialog', async () => {
    mountModal({ open: true, title: '客户', label: '客户详情', dirty: true, guard: false })
    await flushPromises()
    document.querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(document.querySelector('[data-form-guard]')).toBeNull()
    expect(w.emitted('close')).toHaveLength(1)
  })
})
