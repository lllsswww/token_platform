import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ push() {} }),
  onBeforeRouteLeave() {},
}))

import { applyIdentity, clearSession } from '../auth'
import { clearToasts } from '../composables/useToast'
import Tenants from './Tenants.vue'
import Tokens from './Tokens.vue'
import Users from './Users.vue'
import ComputeInstances from './ComputeInstances.vue'
import Channels from './Channels.vue'
import ReconTickets from './ReconTickets.vue'
import Routes from './Routes.vue'

const pad = (i) => String(i).padStart(2, '0')
const make = (n, row) => Array.from({ length: n }, (_, i) => row(i + 1))

// What every paged backend answers: the slice for `page`, `total`, the echoed
// `page_size`, and a plain substring match for `q`.
function serve(all) {
  return (p) => {
    let rows = all
    if (p.q) rows = rows.filter((r) => JSON.stringify(r).includes(p.q))
    const size = p.page_size || 20
    const start = ((p.page || 1) - 1) * size
    return { items: rows.slice(start, start + size), total: rows.length, page: p.page, page_size: size }
  }
}

// one entry per page: how to mount it and how its api call maps to a params object
const pages = [
  {
    name: 'Tenants',
    Page: Tenants,
    caps: ['tenant.write'],
    rows: make(45, (i) => ({ id: i, name: `tenant-${pad(i)}`, status: 'active', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY' })),
    first: 'tenant-01',
    pick: 'tenant-07',
    sort: { column: 'name', key: 'name' },
    install(fn) {
      mocks.listTenants = vi.fn(async (params) => fn(params))
      return { method: 'listTenants', params: (args) => args[0] }
    },
    base: {},
  },
  {
    name: 'Tokens',
    Page: Tokens,
    caps: ['token.write'],
    rows: make(45, (i) => ({ id: i, name: `key-${pad(i)}`, token_prefix: `ab${pad(i)}`, status: 'active', tenant_id: 1, tenant_name: 'Acme', user_id: 0, allowed_models: [], ip_allowlist: [], expire_at: '' })),
    first: 'key-01',
    pick: 'key-07',
    sort: { column: 'tenant_name', key: 'tenant' },
    install(fn) {
      mocks.listTokens = vi.fn(async (status, params) => fn({ ...params, ...(status && status !== 'all' ? { status } : {}) }))
      return { method: 'listTokens', params: (args) => ({ ...args[1], ...(args[0] && args[0] !== 'all' ? { status: args[0] } : {}) }) }
    },
    base: {},
  },
  {
    name: 'Users',
    Page: Users,
    caps: ['iam.write'],
    rows: make(45, (i) => ({ id: i, name: `user-${pad(i)}`, email: '', status: 'active', source: 'local', roles: [], bindings: [] })),
    first: 'user-01',
    pick: 'user-07',
    sort: { column: 'name', key: 'name' },
    install(fn) {
      mocks.listUsers = vi.fn(async (params) => fn(params))
      mocks.listRoles = vi.fn(async () => ({ items: [] }))
      mocks.listTenants = vi.fn(async () => ({ items: [] }))
      return { method: 'listUsers', params: (args) => args[0] }
    },
    base: {},
  },
  {
    name: 'ComputeInstances',
    Page: ComputeInstances,
    caps: ['compute.instance.write'],
    rows: make(45, (i) => ({ instance_id: `inst-${pad(i)}`, model: 'm', pool_name: 'p', pool_id: 1, gpu_count: 1, status: 'running', gpu_type: 'A100', started_at: '' })),
    first: 'inst-01',
    pick: 'inst-07',
    sort: { column: 'pool', key: 'pool' },
    install(fn) {
      mocks.listComputeInstances = vi.fn(async (params) => fn(params))
      return { method: 'listComputeInstances', params: (args) => args[0] }
    },
    base: {},
  },
  {
    name: 'Channels',
    Page: Channels,
    caps: ['channel.write'],
    rows: make(45, (i) => ({ id: i, name: `ch-${pad(i)}`, base_url: 'http://x', status: 'enabled', health: {}, provider_code: '' })),
    first: 'ch-01',
    pick: 'ch-07',
    sort: { column: 'status', key: 'status' },
    install(fn) {
      mocks.listChannels = vi.fn(async (params) => fn(params))
      mocks.listChannelProviders = vi.fn(async () => ({ items: [] }))
      return { method: 'listChannels', params: (args) => args[0] }
    },
    base: {},
  },
  {
    name: 'ReconTickets',
    Page: ReconTickets,
    caps: ['bill.write'],
    rows: make(45, (i) => ({ ticket_no: `T-${pad(i)}`, bill_no: `B-${pad(i)}`, tenant_id: 1, tenant_name: 'Acme', amount_gap: '1', token_gap: 0, funds_gap: '0', status: 'open' })),
    first: 'T-01',
    pick: 'T-07',
    sort: { column: 'ticket_no', key: 'ticket_no' },
    install(fn) {
      mocks.listReconTickets = vi.fn(async (params) => fn(params))
      return { method: 'listReconTickets', params: (args) => args[0] }
    },
    base: { status: 'open' }, // this page starts on "open" tickets
  },
]

let wrapper
async function mountPage(Page) {
  wrapper = mount(Page, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}
const text = () => wrapper.text()
const rowCount = () => wrapper.findAll('[data-dt-row]').length

beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe.each(pages)('$name uses DataTable on the paged endpoint', (cfg) => {
  let spy
  function open(fn) {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: cfg.caps, data_scope: { type: 'platform' } })
    spy = cfg.install(fn || serve(cfg.rows))
  }
  const last = () => spy.params(mocks[spy.method].mock.calls.at(-1))
  const calls = () => mocks[spy.method].mock.calls.length

  it('the first request is page 1 with the default size and shows one page of rows', async () => {
    open()
    await mountPage(cfg.Page)
    expect(last()).toEqual({ page: 1, page_size: 20, ...cfg.base })
    expect(rowCount()).toBe(20)
    expect(text()).toContain(cfg.first)
    expect(wrapper.find('[data-dt-total]').text()).toBe('45')
    expect(wrapper.find('[data-dt-pages]').text()).toBe('3')
    expect(wrapper.find('[data-dt-prev]').attributes('disabled')).toBeDefined()
  })

  it('next and previous page ask the server for that page', async () => {
    open()
    await mountPage(cfg.Page)
    await wrapper.find('[data-dt-next]').trigger('click')
    await flushPromises()
    expect(last()).toMatchObject({ page: 2, page_size: 20 })
    expect(wrapper.find('[data-dt-page]').text()).toBe('2')
    expect(text()).not.toContain(cfg.first)
    await wrapper.find('[data-dt-next]').trigger('click')
    await flushPromises()
    expect(last()).toMatchObject({ page: 3 })
    expect(rowCount()).toBe(5)
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeDefined()
    await wrapper.find('[data-dt-prev]').trigger('click')
    await flushPromises()
    expect(last()).toMatchObject({ page: 2 })
  })

  it('searching sends q, goes back to page 1 and shows only the match', async () => {
    open()
    await mountPage(cfg.Page)
    await wrapper.find('[data-dt-next]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-dt-search]').setValue(cfg.pick)
    await wrapper.find('.dt-search').trigger('submit')
    await flushPromises()
    expect(last()).toMatchObject({ page: 1, q: cfg.pick })
    expect(rowCount()).toBe(1)
    expect(text()).toContain(cfg.pick)
  })

  it('a search with no hit shows the "nothing matched" message, not "nothing exists"', async () => {
    open()
    await mountPage(cfg.Page)
    await wrapper.find('[data-dt-search]').setValue('no-such-thing')
    await wrapper.find('.dt-search').trigger('submit')
    await flushPromises()
    expect(rowCount()).toBe(0)
    expect(wrapper.find('[data-dt-empty]').text()).toContain('没有符合条件')
    expect(wrapper.find('[data-dt-pager]').exists()).toBe(false)
  })

  it('clicking a sortable header sorts on the server (asc, desc, default)', async () => {
    open()
    await mountPage(cfg.Page)
    const btn = () => wrapper.find(`[data-dt-sort="${cfg.sort.column}"]`)
    await btn().trigger('click')
    await flushPromises()
    expect(last()).toMatchObject({ page: 1, sort: cfg.sort.key, order: 'asc' })
    await btn().trigger('click')
    await flushPromises()
    expect(last()).toMatchObject({ sort: cfg.sort.key, order: 'desc' })
    await btn().trigger('click')
    await flushPromises()
    expect('sort' in last()).toBe(false)
    expect('order' in last()).toBe(false)
  })

  it('an empty list shows the empty state', async () => {
    open(() => ({ items: [], total: 0, page: 1, page_size: 20 }))
    await mountPage(cfg.Page)
    expect(wrapper.find('[data-dt-empty]').exists()).toBe(true)
    expect(wrapper.find('[data-dt-error]').exists()).toBe(false)
    expect(wrapper.find('[data-dt-pager]').exists()).toBe(false)
  })

  it('a failing server shows the error and a retry that loads again', async () => {
    let fail = true
    open((p) => {
      if (fail) throw new Error('服务暂时不可用')
      return serve(cfg.rows)(p)
    })
    await mountPage(cfg.Page)
    expect(wrapper.find('[data-dt-error]').text()).toContain('服务暂时不可用')
    expect(wrapper.find('[data-dt-empty]').exists()).toBe(false)
    fail = false
    const before = calls()
    await wrapper.find('[data-dt-retry]').trigger('click')
    await flushPromises()
    expect(calls()).toBe(before + 1)
    expect(wrapper.find('[data-dt-error]').exists()).toBe(false)
    expect(rowCount()).toBe(20)
  })

  it('while the first page is on its way the loading state is visible', async () => {
    let release
    open(() => new Promise((resolve) => { release = () => resolve(serve(cfg.rows)({ page: 1 })) }))
    wrapper = mount(cfg.Page, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
    await flushPromises()
    expect(wrapper.find('[data-dt-loading]').exists()).toBe(true)
    release()
    await flushPromises()
    expect(wrapper.find('[data-dt-loading]').exists()).toBe(false)
    expect(rowCount()).toBe(20)
  })

  it('without a paged answer (no total) the page still shows its rows', async () => {
    open(() => ({ items: cfg.rows.slice(0, 3) }))
    await mountPage(cfg.Page)
    expect(rowCount()).toBe(3)
  })
})

describe('page specifics', () => {
  it('Tokens: the status filter is sent as the status argument and returns to page 1', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['token.write'], data_scope: { type: 'platform' } })
    mocks.listTokens = vi.fn(async () => ({ items: [], total: 0 }))
    await mountPage(Tokens)
    expect(mocks.listTokens).toHaveBeenLastCalledWith('all', { page: 1, page_size: 20 })
    await wrapper.find('[data-filter-status]').setValue('frozen')
    await flushPromises()
    expect(mocks.listTokens).toHaveBeenLastCalledWith('frozen', { page: 1, page_size: 20 })
    expect(wrapper.find('[data-dt-empty]').text()).toContain('已冻结')
  })

  it('ComputeInstances: the status filter is a request parameter', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['compute.instance.write'], data_scope: { type: 'platform' } })
    mocks.listComputeInstances = vi.fn(async () => ({ items: [], total: 0 }))
    await mountPage(ComputeInstances)
    expect('status' in mocks.listComputeInstances.mock.calls.at(-1)[0]).toBe(false)
    await wrapper.find('[data-filter-status]').setValue('running')
    await flushPromises()
    expect(mocks.listComputeInstances.mock.calls.at(-1)[0]).toEqual({ page: 1, page_size: 20, status: 'running' })
  })

  it('ReconTickets: the bill filter and the status filter combine with paging', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['bill.write'], data_scope: { type: 'platform' } })
    mocks.listReconTickets = vi.fn(async () => ({ items: [], total: 0 }))
    await mountPage(ReconTickets)
    await wrapper.find('[data-filter-bill]').setValue('  BILL-9 ')
    await wrapper.find('[data-filter-apply]').trigger('click')
    await flushPromises()
    expect(mocks.listReconTickets.mock.calls.at(-1)[0]).toEqual({ page: 1, page_size: 20, status: 'open', bill_no: 'BILL-9' })
    await wrapper.find('[data-filter-status]').setValue('')
    await flushPromises()
    expect(mocks.listReconTickets.mock.calls.at(-1)[0]).toEqual({ page: 1, page_size: 20, bill_no: 'BILL-9' })
  })

  it('Tenants: hiding an optional column removes it from the header and the rows', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.write'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async (p) => serve(pages[0].rows)(p))
    await mountPage(Tenants)
    expect(wrapper.findAll('th').map((t) => t.text())).toContain('宽限截止')
    await wrapper.find('[data-dt-col-toggle="grace"]').setValue(false)
    expect(wrapper.findAll('th').map((t) => t.text())).not.toContain('宽限截止')
  })

  it('Tenants: the actions column only exists with a write capability', async () => {
    applyIdentity({ user: { id: 1, name: 'viewer' }, capabilities: ['tenant.read'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async (p) => serve(pages[0].rows)(p))
    await mountPage(Tenants)
    expect(wrapper.findAll('th').map((t) => t.text())).not.toContain('操作')
  })

  it('Users: roles still load once for the edit form; tenants are not preloaded', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['iam.write', 'tenant.read'], data_scope: { type: 'platform' } })
    mocks.listUsers = vi.fn(async (p) => serve(pages[2].rows)(p))
    mocks.listRoles = vi.fn(async () => ({ items: [{ id: 1, code: 'admin', name: '管理员' }] }))
    mocks.listTenants = vi.fn(async () => ({ items: [{ id: 1, name: 'Acme' }] }))
    await mountPage(Users)
    expect(mocks.listRoles).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants).not.toHaveBeenCalled()
    await wrapper.find('[data-dt-next]').trigger('click')
    await flushPromises()
    expect(mocks.listRoles).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(mocks.listUsers).toHaveBeenCalledTimes(2)
  })

  it('Channels: the provider form data does not depend on the page of channels', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['channel.write'], data_scope: { type: 'platform' } })
    mocks.listChannels = vi.fn(async (p) => serve(pages[4].rows)(p))
    mocks.listChannelProviders = vi.fn(async () => ({ items: [{ code: 'openai', name: 'OpenAI', channel: { id: 33, name: 'ch-33', status: 'enabled' } }] }))
    await mountPage(Channels)
    expect(mocks.listChannelProviders).toHaveBeenCalledTimes(1)
    await wrapper.find('[data-dt-next]').trigger('click')
    await flushPromises()
    expect(mocks.listChannelProviders).toHaveBeenCalledTimes(1)
  })
})

describe('Routes keeps the whole list and searches it on the page', () => {
  const routeRows = [
    { id: 1, public_model: 'gpt-a', upstream_model: 'up-a', channel_id: 1, channel_name: 'alpha', status: 'enabled', weight: 1, modality: 'chat' },
    { id: 2, public_model: 'gpt-a', upstream_model: 'up-a2', channel_id: 2, channel_name: 'beta', status: 'enabled', weight: 3, modality: 'chat' },
    { id: 3, public_model: 'img-b', upstream_model: 'up-b', channel_id: 2, channel_name: 'beta', status: 'enabled', weight: 1, modality: 'image' },
  ]

  beforeEach(() => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['route.write'], data_scope: { type: 'platform' } })
    mocks.listRoutes = vi.fn(async () => ({ items: routeRows }))
  })

  it('loads without a page parameter (the share and sibling checks need every row)', async () => {
    await mountPage(Routes)
    expect(mocks.listRoutes.mock.calls.every((c) => c.length === 0)).toBe(true)
    expect(wrapper.findAll('.model-card')).toHaveLength(2)
  })

  it('search narrows the groups by model, upstream model or channel, and keeps a model whole', async () => {
    await mountPage(Routes)
    const search = wrapper.find('[data-routes-search]')
    await search.setValue('img')
    expect(wrapper.findAll('.model-card')).toHaveLength(1)
    await search.setValue('alpha')
    expect(wrapper.findAll('.model-card')).toHaveLength(1)
    expect(wrapper.find('.model-card').text()).toContain('beta') // the sibling row of gpt-a stays
    expect(wrapper.find('.model-card').text()).toContain('50%'.replace('50', '25')) // shares still count both rows
    await search.setValue('zzz')
    expect(wrapper.findAll('.model-card')).toHaveLength(0)
    expect(wrapper.find('[data-routes-empty]').text()).toContain('没有符合搜索条件')
    await search.setValue('')
    expect(wrapper.findAll('.model-card')).toHaveLength(2)
  })
})
