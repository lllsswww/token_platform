import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import DataTable from './DataTable.vue'

const columns = [
  { key: 'name', title: '名称', sortable: true },
  { key: 'status', title: '状态', sortable: true, sortKey: 'st' },
  { key: 'note', title: '备注', optional: true },
  { key: 'size', title: '卡数', align: 'num' },
]
const rows = [
  { id: 1, name: 'alpha', status: 'on', note: 'n1', size: 4 },
  { id: 2, name: 'beta', status: 'off', note: 'n2', size: 8 },
]

let wrapper
function show(props = {}, slots = {}) {
  wrapper = mount(DataTable, { props: { columns, rows, total: 2, loaded: true, ...props }, slots })
  return wrapper
}
afterEach(() => wrapper?.unmount())

describe('DataTable states', () => {
  it('renders the rows and the header titles', () => {
    show()
    expect(wrapper.findAll('[data-dt-row]')).toHaveLength(2)
    expect(wrapper.text()).toContain('alpha')
    expect(wrapper.findAll('th').map((t) => t.text().replace(/[↑↓]/g, '').trim())).toEqual(['名称', '状态', '备注', '卡数'])
  })

  it('first load shows a skeleton and no table', () => {
    show({ rows: [], total: 0, loaded: false, loading: true })
    expect(wrapper.find('[data-dt-loading]').exists()).toBe(true)
    expect(wrapper.find('table').exists()).toBe(false)
    expect(wrapper.find('[data-dt-empty]').exists()).toBe(false)
    expect(wrapper.find('[data-dt]').attributes('aria-busy')).toBe('true')
  })

  it('a refresh keeps the rows on screen and dims them', () => {
    show({ loading: true })
    expect(wrapper.find('[data-dt-loading]').exists()).toBe(false)
    expect(wrapper.findAll('[data-dt-row]')).toHaveLength(2)
    expect(wrapper.find('.table-wrap').classes()).toContain('dt-busy')
  })

  it('empty: a message in the table body, with the header still there', () => {
    show({ rows: [], total: 0, emptyText: '还没有租户' })
    expect(wrapper.find('[data-dt-empty]').text()).toBe('还没有租户')
    expect(wrapper.find('thead').exists()).toBe(true)
    expect(wrapper.find('[data-dt-empty] td').attributes('colspan')).toBe('4')
    expect(wrapper.find('[data-dt-pager]').exists()).toBe(false)
  })

  it('empty after a search or filter says nothing matched, not "nothing exists"', () => {
    show({ rows: [], total: 0, filtered: true, emptyText: '还没有租户' })
    expect(wrapper.find('[data-dt-empty]').text()).toContain('没有符合条件')
    expect(wrapper.find('[data-dt-empty]').text()).not.toContain('还没有租户')
  })

  it('the empty slot overrides the text', () => {
    show({ rows: [], total: 0 }, { empty: '<b data-custom>换个说法</b>' })
    expect(wrapper.find('[data-custom]').exists()).toBe(true)
  })

  it('error: a visible line with a retry button; rows from before stay', async () => {
    show({ error: '服务暂时不可用' })
    expect(wrapper.find('[data-dt-error]').text()).toContain('服务暂时不可用')
    expect(wrapper.findAll('[data-dt-row]')).toHaveLength(2)
    await wrapper.find('[data-dt-retry]').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
  })

  it('error on the first load: the error and no empty-state claim', () => {
    show({ rows: [], total: 0, loaded: false, error: '连不上' })
    expect(wrapper.find('[data-dt-error]').exists()).toBe(true)
    expect(wrapper.find('[data-dt-empty]').exists()).toBe(false)
    expect(wrapper.find('table').exists()).toBe(false)
  })
})

describe('DataTable cells', () => {
  it('a cell slot gets the row and the value; others show the field', () => {
    show({}, { 'cell-status': '<template #cell-status="{ row, value }"><i data-s>{{ row.id }}:{{ value }}</i></template>' })
    const cells = wrapper.findAll('[data-s]').map((e) => e.text())
    expect(cells).toEqual(['1:on', '2:off'])
    expect(wrapper.find('tbody tr td').text()).toBe('alpha')
  })

  it('get(row) feeds the default cell and numeric columns align right', () => {
    show({ columns: [{ key: 'x', title: 'X', get: (r) => `#${r.id}`, align: 'num' }] })
    expect(wrapper.find('tbody td').text()).toBe('#1')
    expect(wrapper.find('tbody td').classes()).toContain('num')
    expect(wrapper.find('th').classes()).toContain('num')
  })

  it('rowKey may be a function', () => {
    show({ rowKey: (r) => `k-${r.name}` })
    expect(wrapper.findAll('[data-dt-row]')).toHaveLength(2)
  })
})

describe('DataTable pager', () => {
  const many = { total: 45, pageSize: 20 }

  it('first page: previous is disabled, next is not', () => {
    show({ ...many, page: 1 })
    expect(wrapper.find('[data-dt-prev]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-dt-total]').text()).toBe('45')
    expect(wrapper.find('[data-dt-page]').text()).toBe('1')
    expect(wrapper.find('[data-dt-pages]').text()).toBe('3')
  })

  it('last page: next is disabled, previous is not', () => {
    show({ ...many, page: 3 })
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-dt-prev]').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-dt-pager]').text()).toContain('41–45')
  })

  it('total 0: no pager at all', () => {
    show({ rows: [], total: 0 })
    expect(wrapper.find('[data-dt-pager]').exists()).toBe(false)
  })

  it('a single page still shows the count but both buttons are disabled', () => {
    show({ total: 2, page: 1 })
    expect(wrapper.find('[data-dt-pager]').exists()).toBe(true)
    expect(wrapper.find('[data-dt-prev]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeDefined()
  })

  it('the buttons ask for the neighbouring page', async () => {
    show({ ...many, page: 2 })
    await wrapper.find('[data-dt-prev]').trigger('click')
    await wrapper.find('[data-dt-next]').trigger('click')
    expect(wrapper.emitted('page')).toEqual([[1], [3]])
  })

  it('buttons are disabled while a page is loading', () => {
    show({ ...many, page: 2, loading: true })
    expect(wrapper.find('[data-dt-prev]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeDefined()
  })

  it('a stale page number past the end is shown as the last page', () => {
    show({ ...many, page: 9 })
    expect(wrapper.find('[data-dt-page]').text()).toBe('3')
    expect(wrapper.find('[data-dt-next]').attributes('disabled')).toBeDefined()
  })
})

describe('DataTable sorting', () => {
  it('only sortable headers are buttons, and they emit the server key', async () => {
    show()
    expect(wrapper.findAll('[data-dt-sort]').map((b) => b.attributes('data-dt-sort'))).toEqual(['name', 'status'])
    await wrapper.find('[data-dt-sort="status"]').trigger('click')
    expect(wrapper.emitted('sort')).toEqual([['st']])
  })

  it('aria-sort and the arrow follow sort/order', () => {
    show({ sort: 'st', order: 'desc' })
    const ths = wrapper.findAll('th')
    expect(ths[0].attributes('aria-sort')).toBe('none')
    expect(ths[1].attributes('aria-sort')).toBe('descending')
    expect(ths[1].text()).toContain('↓')
    expect(ths[2].attributes('aria-sort')).toBeUndefined()
  })

  it('ascending', () => {
    show({ sort: 'name', order: 'asc' })
    expect(wrapper.findAll('th')[0].attributes('aria-sort')).toBe('ascending')
    expect(wrapper.findAll('th')[0].text()).toContain('↑')
  })
})

describe('DataTable search', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('Enter searches at once', async () => {
    show({ q: '' })
    await wrapper.find('[data-dt-search]').setValue('acme')
    await wrapper.find('form').trigger('submit')
    expect(wrapper.emitted('search')).toEqual([['acme']])
  })

  it('typing searches by itself after a pause, once', async () => {
    show({ q: '' })
    const input = wrapper.find('[data-dt-search]')
    await input.setValue('a')
    await input.setValue('ac')
    await input.setValue('acm')
    expect(wrapper.emitted('search')).toBeUndefined()
    vi.advanceTimersByTime(349)
    expect(wrapper.emitted('search')).toBeUndefined()
    vi.advanceTimersByTime(2)
    expect(wrapper.emitted('search')).toEqual([['acm']])
  })

  it('Enter cancels the pending pause so the search is not sent twice', async () => {
    show({ q: '' })
    await wrapper.find('[data-dt-search]').setValue('x')
    await wrapper.find('form').trigger('submit')
    vi.advanceTimersByTime(1000)
    expect(wrapper.emitted('search')).toEqual([['x']])
  })

  it('leaving the page cancels a pending search', async () => {
    show({ q: '' })
    await wrapper.find('[data-dt-search]').setValue('x')
    const gone = wrapper
    wrapper = null
    gone.unmount()
    vi.advanceTimersByTime(1000)
    expect(gone.emitted('search')).toBeUndefined()
  })

  it('the box follows the applied q (a reset clears it)', async () => {
    show({ q: 'old' })
    expect(wrapper.find('[data-dt-search]').element.value).toBe('old')
    await wrapper.setProps({ q: '' })
    expect(wrapper.find('[data-dt-search]').element.value).toBe('')
  })

  it('can be turned off', () => {
    show({ searchable: false })
    expect(wrapper.find('[data-dt-search]').exists()).toBe(false)
  })
})

describe('DataTable column switch', () => {
  it('lists the optional columns only, and hides one when unticked', async () => {
    show()
    const toggles = wrapper.findAll('[data-dt-col-toggle]')
    expect(toggles.map((t) => t.attributes('data-dt-col-toggle'))).toEqual(['note'])
    expect(wrapper.text()).toContain('n1')
    await toggles[0].setValue(false)
    expect(wrapper.findAll('th').map((t) => t.text().replace(/[↑↓]/g, '').trim())).toEqual(['名称', '状态', '卡数'])
    expect(wrapper.text()).not.toContain('n1')
    expect(wrapper.find('tbody tr').findAll('td')).toHaveLength(3)
    await wrapper.find('[data-dt-col-toggle="note"]').setValue(true)
    expect(wrapper.text()).toContain('n1')
  })

  it('no menu when no column is optional', () => {
    show({ columns: [{ key: 'name', title: '名称' }] })
    expect(wrapper.find('[data-dt-cols]').exists()).toBe(false)
  })

  it('the empty row spans only the visible columns', async () => {
    show({ rows: [], total: 0 })
    await wrapper.find('[data-dt-col-toggle="note"]').setValue(false)
    expect(wrapper.find('[data-dt-empty] td').attributes('colspan')).toBe('3')
  })
})

describe('DataTable slots', () => {
  it('toolbar and above are rendered, above sits between the toolbar and the table', () => {
    show({}, { toolbar: '<button data-tb>新建</button>', above: '<form data-above></form>' })
    const html = wrapper.html()
    expect(html.indexOf('data-tb')).toBeLessThan(html.indexOf('data-above'))
    expect(html.indexOf('data-above')).toBeLessThan(html.indexOf('<table'))
  })
})
