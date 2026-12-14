import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
const route = reactive({ query: {} })
const routeGuards = []
const pushed = []
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: (path) => pushed.push(path) }),
  onBeforeRouteLeave: (fn) => { routeGuards.push(fn) },
}))

import { applyIdentity, clearSession } from '../auth'
import { draftStorageKey } from '../composables/formDraft'
import Tenants from './Tenants.vue'
import Channels from './Channels.vue'
import Routes from './Routes.vue'

let w

function clearDrafts() {
  for (const key of Object.keys(localStorage)) {
    if (key.startsWith('token-ops.form-draft')) localStorage.removeItem(key)
  }
}

beforeEach(() => {
  route.query = {}
  routeGuards.length = 0
  pushed.length = 0
  clearDrafts()
  document.body.classList.remove('form-modal-open')
})

afterEach(() => {
  w?.unmount()
  w = null
  clearDrafts()
  clearSession()
  document.body.classList.remove('form-modal-open')
})

function modal(label) {
  return document.body.querySelector(`[aria-label="${label}"]`)
}

function typeInto(root, value) {
  const input = root.querySelector('input:not([type="hidden"]):not([readonly])')
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

async function openPage(page) {
  w = mount(page, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}

describe('tenant, channel and route dialogs', () => {
  it('opens a tenant in a centered dialog and closes it without a draft prompt', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read', 'tenant.write'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async () => ({
      items: [{ id: 4, name: '北海', status: 'active', kind: 'enterprise', kyc_status: 'verified', login_ready: true, account_ready: true, opened: true, billing_mode: 'prepaid' }],
      total: 1, page: 1, page_size: 20,
    }))
    await openPage(Tenants)
    await w.find('.tn-name').trigger('click')
    const detail = modal('客户详情')
    expect(detail).toBeTruthy()
    expect(detail.classList.contains('form-modal')).toBe(true)
    expect(detail.textContent).toContain('北海')
    expect(document.body.querySelector('.drawer')).toBeNull()
    detail.querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(modal('客户详情')).toBeNull()
    expect(document.querySelector('[data-form-guard]')).toBeNull()
  })

  it('keeps an unfinished tenant form as a draft and restores it without the password', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.write'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 }))
    await openPage(Tenants)
    const create = w.findAll('button').find((b) => b.text() === '新建客户')
    await create.trigger('click')
    await flushPromises()
    expect(modal('客户资料')).toBeTruthy()
    modal('客户资料').querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(document.querySelector('[data-form-guard]')).toBeNull()
    expect(modal('客户资料')).toBeNull()

    await create.trigger('click')
    await flushPromises()
    const form = modal('客户资料')
    typeInto(form, '草稿客户')
    const password = form.querySelector('input[type="password"]')
    password.value = 's3cret-pass'
    password.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    form.querySelector('[data-modal-close]').click()
    await flushPromises()
    const guard = document.querySelector('[data-form-guard]')
    expect(guard.textContent).toContain('保存草稿')
    expect(guard.textContent).toContain('放弃')
    expect(guard.textContent).toContain('取消关闭')
    guard.querySelector('[data-guard-cancel]').click()
    await flushPromises()
    expect(modal('客户资料')).toBeTruthy()

    modal('客户资料').querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-draft]').click()
    await flushPromises()
    expect(modal('客户资料')).toBeNull()
    const stored = localStorage.getItem(draftStorageKey('tenants', 1))
    expect(stored).toContain('草稿客户')
    expect(stored).not.toContain('s3cret-pass')
    const dock = document.querySelector('[data-draft-dock]')
    expect(dock.textContent).toContain('未完成草稿')
    dock.querySelector('[data-draft-toggle]').click()
    await flushPromises()
    dock.querySelector('[data-draft-resume]').click()
    await flushPromises()
    const again = modal('客户资料')
    expect(again.querySelector('[data-draft-note]').textContent).toContain('已恢复')
    expect(again.querySelector('input').value).toBe('草稿客户')
    expect(again.querySelector('input[type="password"]').value).toBe('')
    again.querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(document.querySelector('[data-form-guard]')).toBeNull()
    expect(document.querySelector('[data-draft-dock]')).toBeTruthy()

    document.querySelector('[data-draft-toggle]').click()
    await flushPromises()
    document.querySelector('[data-draft-resume]').click()
    await flushPromises()
    const edited = modal('客户资料')
    edited.querySelector('input').value = '改过的客户'
    edited.querySelector('input').dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    edited.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-discard]').click()
    await flushPromises()
    expect(document.querySelector('[data-draft-dock]')).toBeNull()
    expect(localStorage.getItem(draftStorageKey('tenants', 1))).toBeNull()
  })

  it('opens channel import and route create in the same dialog, and restores a route draft', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['channel.write'], data_scope: { type: 'platform' } })
    mocks.listChannels = vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 }))
    mocks.listChannelProviders = vi.fn(async () => ({ items: [] }))
    await openPage(Channels)
    const importBtn = w.findAll('button').find((b) => b.text() === '导入渠道')
    await importBtn.trigger('click')
    await flushPromises()
    const channel = modal('渠道')
    expect(channel).toBeTruthy()
    typeInto(channel, 'local-draft')
    await flushPromises()
    channel.querySelector('[data-modal-close]').click()
    await flushPromises()
    expect(document.querySelector('[data-form-guard]').textContent).toContain('保存草稿')
    document.querySelector('[data-guard-discard]').click()
    await flushPromises()
    expect(modal('渠道')).toBeNull()
    expect(document.querySelector('[data-draft-dock]')).toBeNull()

    w.unmount()
    clearSession()
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['route.write'], data_scope: { type: 'platform' } })
    mocks.listRoutes = vi.fn(async () => ({ items: [] }))
    w = mount(Routes, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
    await flushPromises()
    const create = w.findAll('button').find((b) => b.text() === '新建映射')
    await create.trigger('click')
    await flushPromises()
    const mapping = modal('映射')
    expect(mapping).toBeTruthy()
    const model = mapping.querySelector('input')
    model.value = 'draft-model'
    model.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    mapping.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-draft]').click()
    await flushPromises()
    expect(modal('映射')).toBeNull()
    const dock = document.querySelector('[data-draft-dock]')
    dock.querySelector('[data-draft-toggle]').click()
    await flushPromises()
    expect(dock.textContent).toContain('新建映射')
    dock.querySelector('[data-draft-resume]').click()
    await flushPromises()
    expect(modal('映射').querySelector('input').value).toBe('draft-model')
    expect(localStorage.getItem(draftStorageKey('routes', 1))).not.toMatch(/password|credential/)
  })

  it('blocks leaving the page while a tenant form still has unsaved changes', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.write'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 }))
    await openPage(Tenants)
    const create = w.findAll('button').find((b) => b.text() === '新建客户')
    await create.trigger('click')
    await flushPromises()
    typeInto(modal('客户资料'), '未保存')
    await flushPromises()
    const guard = routeGuards.at(-1)
    expect(guard({ fullPath: '/channels' })).toBe(false)
    await flushPromises()
    expect(document.querySelector('[data-form-guard]').textContent).toContain('保存草稿')
    document.querySelector('[data-guard-draft]').click()
    await flushPromises()
    expect(pushed).toEqual(['/channels'])
    expect(localStorage.getItem(draftStorageKey('tenants', 1))).toContain('未保存')
  })
})
