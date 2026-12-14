import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, reactive, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { draftAge, draftStorageKey, formSnapshot, readDraftMap, stripSecrets, useDraftPage, useDraftSession, useFormDrafts } from './formDraft'
import { applyIdentity, clearSession } from '../auth'

function memory() {
  const data = new Map()
  return {
    getItem: (key) => (data.has(key) ? data.get(key) : null),
    setItem: (key, value) => data.set(key, String(value)),
    removeItem: (key) => data.delete(key),
  }
}

afterEach(() => clearSession())

describe('form drafts', () => {
  it('treats key order as the same snapshot and drops secrets only when asked', () => {
    expect(formSnapshot({ b: 1, a: 'x' })).toBe(formSnapshot({ a: 'x', b: 1 }))
    expect(formSnapshot({ password: 'p', name: 'n' })).not.toBe(formSnapshot({ name: 'n' }))
    expect(stripSecrets({ password: 'p', credential: 'k', extraKey: 'e', name: 'n', rows: [{ credential: 'x', id: 'm' }] })).toEqual({
      name: 'n',
      rows: [{ id: 'm' }],
    })
    expect(stripSecrets({ name: 'n', client_secret: 'c', apiKey: 'k' })).toEqual({ name: 'n' })
  })

  it('keeps drafts per account and omits secrets from storage', () => {
    const storage = memory()
    applyIdentity({ user: { id: 7, name: 'ops' }, capabilities: [] })
    const book = useFormDrafts('tenants', storage)
    expect(book.save('customer:new', { title: '新建客户', hint: '甲', payload: { name: '甲', password: 'secret' } })).toBe(true)
    expect(book.drafts.value).toHaveLength(1)
    expect(book.drafts.value[0].payload).toEqual({ name: '甲' })
    expect(storage.getItem(draftStorageKey('tenants', 7))).not.toContain('secret')

    applyIdentity({ user: { id: 8, name: 'other' }, capabilities: [] })
    const other = useFormDrafts('tenants', storage)
    expect(other.drafts.value).toHaveLength(0)
    expect(readDraftMap(storage, 'tenants', 7)['customer:new'].title).toBe('新建客户')
  })

  it('drops a resumed draft on abandon and keeps a fresh draft when the new session is discarded', () => {
    const storage = memory()
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: [] })
    const session = useDraftSession('tenants', storage)
    session.arm({ name: '' }, false)
    expect(session.dirty({ name: '甲' })).toBe(true)
    expect(session.keep('customer:new', { title: '新建客户', hint: '甲', payload: { name: '甲', password: 'secret' } })).toBe(true)
    session.arm({ name: '甲' }, true)
    session.abandon('customer:new')
    expect(session.book.drafts.value).toHaveLength(0)

    session.arm({ name: '' }, false)
    session.keep('customer:new', { title: '新建客户', hint: '乙', payload: { name: '乙' } })
    session.arm({ name: '' }, false)
    session.abandon('customer:new')
    expect(session.book.drafts.value).toHaveLength(1)
    session.settle('customer:new')
    expect(session.book.drafts.value).toHaveLength(0)
  })

  it('keeps a page draft without the secret and restores it into the same slot', () => {
    const storage = memory()
    applyIdentity({ user: { id: 3, name: 'ops' }, capabilities: [] })
    const Comp = defineComponent({
      setup() {
        const form = reactive({ id: null, name: '', password: '' })
        const editing = ref(false)
        const page = useDraftPage('demo', storage)
        const record = page.track({
          kind: 'item',
          open: editing,
          slot: () => (form.id ? `item:${form.id}` : 'item:new'),
          payload: () => ({ id: form.id, name: form.name, password: form.password }),
          title: () => '新建',
          hint: () => form.name,
          apply(payload) {
            form.id = payload.id ?? null
            form.name = payload.name || ''
            form.password = ''
          },
        })
        return { form, editing, page, record }
      },
      template: '<div />',
    })
    const wrapper = mount(Comp)
    wrapper.vm.record.openFresh(() => {
      wrapper.vm.form.name = '甲'
      wrapper.vm.form.password = 'secret'
    })
    expect(wrapper.vm.editing).toBe(true)
    expect(wrapper.vm.record.dirty.value).toBe(false)
    wrapper.vm.form.name = '乙'
    expect(wrapper.vm.record.dirty.value).toBe(true)
    wrapper.vm.record.onDraft()
    expect(wrapper.vm.editing).toBe(false)
    expect(wrapper.vm.page.drafts.value).toHaveLength(1)
    expect(wrapper.vm.page.drafts.value[0].payload).toEqual({ id: null, name: '乙' })
    wrapper.vm.page.resume(wrapper.vm.page.drafts.value[0])
    expect(wrapper.vm.form.name).toBe('乙')
    expect(wrapper.vm.form.password).toBe('')
    expect(wrapper.vm.page.resumed.value).toBe(true)
    wrapper.unmount()
  })

  it('formats draft age', () => {
    const now = Date.parse('2026-12-14T03:00:00Z')
    expect(draftAge('2026-12-14T02:59:30Z', now)).toBe('刚刚')
    expect(draftAge('2026-12-14T02:40:00Z', now)).toBe('20 分钟前')
    expect(draftAge('2026-12-13T03:00:00Z', now)).toBe('1 天前')
  })
})
