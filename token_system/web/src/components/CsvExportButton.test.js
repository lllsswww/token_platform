import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const downloads = []
vi.mock('../csv-export', () => ({
  downloadCSV: (base, columns, rows) => downloads.push({ base, columns, rows }),
}))

const exportApi = vi.hoisted(() => ({
  createExport: vi.fn(),
  getExport: vi.fn(),
  downloadExport: vi.fn(),
}))
vi.mock('../api', () => ({ api: exportApi }))

import CsvExportButton from './CsvExportButton.vue'

const columns = [{ title: 'ID', key: 'id' }]
const local = (y, m, d) => new Date(y, m - 1, d, 0, 0, 0)
let wrapper

beforeEach(() => {
  downloads.length = 0
  exportApi.createExport.mockReset()
  exportApi.getExport.mockReset()
  exportApi.downloadExport.mockReset()
})
afterEach(() => { wrapper?.unmount(); wrapper = null })

function backend(n, size = 100) {
  const calls = []
  const fn = vi.fn(async (req) => {
    calls.push(req)
    const start = (req.page - 1) * size
    return { items: Array.from({ length: Math.max(0, Math.min(size, n - start)) }, (_, i) => ({ id: start + i + 1 })), total: n }
  })
  return { fn, calls }
}

function mountPanel(props = {}) {
  wrapper = mount(CsvExportButton, {
    attachTo: document.body,
    props: { filename: '审计', columns, rows: [{ id: 1 }, { id: 2 }], ...props },
  })
  return wrapper
}
const $ = (sel) => wrapper.find(sel)
async function openPanel() {
  await $('[data-csv-open]').trigger('click')
}
async function setDates(from, to) {
  await $('[data-csv-from]').setValue(from)
  await $('[data-csv-to]').setValue(to)
}

describe('without fetchPage (the plain button)', () => {
  it('exports exactly the rows it was given and has no panel', async () => {
    wrapper = mount(CsvExportButton, { props: { filename: '价格总览', columns, rows: [{ id: 7 }] } })
    expect(wrapper.find('[data-csv-open]').exists()).toBe(false)
    await wrapper.find('button').trigger('click')
    expect(downloads).toEqual([{ base: '价格总览', columns, rows: [{ id: 7 }] }])
  })

  it('is disabled when there is nothing to export', () => {
    wrapper = mount(CsvExportButton, { props: { filename: 'x', columns, rows: [] } })
    expect(wrapper.find('button').attributes('disabled')).toBeDefined()
  })
})

describe('with fetchPage (the date range panel)', () => {
  it('shows only a button until it is clicked, and the click toggles the panel', async () => {
    mountPanel({ fetchPage: backend(1).fn })
    expect($('[data-csv-panel]').exists()).toBe(false)
    await openPanel()
    expect($('[data-csv-panel]').exists()).toBe(true)
    expect($('[data-csv-open]').attributes('aria-expanded')).toBe('true')
    await openPanel()
    expect($('[data-csv-panel]').exists()).toBe(false)
  })

  it('names the date it filters on', async () => {
    mountPanel({ fetchPage: backend(1).fn, dateLabel: '操作时间' })
    await openPanel()
    expect($('[data-csv-panel]').text()).toContain('按操作时间导出')
  })

  it('exports every page of the chosen days, named after them', async () => {
    const b = backend(230)
    mountPanel({ fetchPage: b.fn })
    await openPanel()
    await setDates('2026-11-04', '2026-11-05')
    await $('[data-csv-run]').trigger('click')
    await flushPromises()

    expect(b.calls.map((c) => c.page)).toEqual([1, 2, 3])
    for (const c of b.calls) {
      expect(c.from).toBe(local(2026, 11, 4).toISOString())
      expect(c.to).toBe(local(2026, 11, 6).toISOString()) // the end date is included, to is exclusive
    }
    expect(downloads).toHaveLength(1)
    expect(downloads[0].base).toBe('审计_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(230) // not the 2 rows on screen
    expect($('[data-csv-notice]').text()).toContain('已导出 230 行')
  })

  it('without dates exports everything the filters give, under the plain name', async () => {
    const b = backend(120)
    mountPanel({ fetchPage: b.fn })
    await openPanel()
    expect($('[data-csv-run]').text()).toContain('导出全部')
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect('from' in b.calls[0]).toBe(false)
    expect('to' in b.calls[0]).toBe(false)
    expect(downloads[0].base).toBe('审计')
    expect(downloads[0].rows).toHaveLength(120)
  })

  it('the button says 导出所选区间 once a date is chosen', async () => {
    mountPanel({ fetchPage: backend(1).fn })
    await openPanel()
    await $('[data-csv-from]').setValue('2026-11-01')
    expect($('[data-csv-run]').text()).toContain('导出所选区间')
  })

  it('a quick pick fills both dates; 清除 empties them', async () => {
    mountPanel({ fetchPage: backend(1).fn })
    await openPanel()
    await $('[data-csv-preset="today"]').trigger('click')
    const today = new Date()
    const want = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`
    expect($('[data-csv-from]').element.value).toBe(want)
    expect($('[data-csv-to]').element.value).toBe(want)
    await $('[data-csv-preset="7d"]').trigger('click')
    expect($('[data-csv-from]').element.value).not.toBe(want)
    expect($('[data-csv-to]').element.value).toBe(want)
    await $('[data-csv-preset="clear"]').trigger('click')
    expect($('[data-csv-from]').element.value).toBe('')
    expect($('[data-csv-to]').element.value).toBe('')
  })

  it('refuses an inverted window and does not call the server', async () => {
    const b = backend(10)
    mountPanel({ fetchPage: b.fn })
    await openPanel()
    await setDates('2026-11-10', '2026-11-02')
    expect($('[data-csv-problem]').text()).toBe('结束日期不能早于开始日期')
    expect($('[data-csv-run]').attributes('disabled')).toBeDefined()
    await $('[data-csv-run]').trigger('click')
    await $('[data-csv-from]').trigger('keydown.enter')
    await flushPromises()
    expect(b.fn).not.toHaveBeenCalled()
    expect(downloads).toHaveLength(0)
  })

  it('one single day is a valid window', async () => {
    const b = backend(3)
    mountPanel({ fetchPage: b.fn })
    await openPanel()
    await setDates('2026-11-04', '2026-11-04')
    expect($('[data-csv-problem]').exists()).toBe(false)
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect(b.calls[0].to).toBe(local(2026, 11, 5).toISOString())
    expect(downloads).toHaveLength(1)
  })

  it('Enter in a date box exports instead of submitting the page form around it', async () => {
    const b = backend(2)
    wrapper = mount({
      components: { CsvExportButton },
      template: '<form data-form @submit.prevent="$emit(\'submit\')"><CsvExportButton filename="x" :columns="columns" :fetch-page="fetchPage" /></form>',
      data: () => ({ columns }),
      methods: { fetchPage: b.fn },
    }, { attachTo: document.body })
    await wrapper.find('[data-csv-open]').trigger('click')
    // a browser submits the form on Enter unless the keydown is default-prevented
    const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
    wrapper.find('[data-csv-from]').element.dispatchEvent(enter)
    await flushPromises()
    expect(enter.defaultPrevented).toBe(true)
    expect(b.fn).toHaveBeenCalledTimes(1)
    expect(downloads).toHaveLength(1)
  })

  it('an empty window makes no file and says so', async () => {
    mountPanel({ fetchPage: backend(0).fn })
    await openPanel()
    await setDates('2026-01-01', '2026-01-02')
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect(downloads).toHaveLength(0)
    expect($('[data-csv-notice]').text()).toContain('这个日期区间没有数据')
  })

  it('cuts at the limit and says how many there really are', async () => {
    mountPanel({ fetchPage: backend(1000).fn, maxRows: 250 })
    await openPanel()
    expect($('[data-csv-hint]').text()).toContain('一次最多 250 行')
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect(downloads[0].rows).toHaveLength(250)
    const note = $('[data-csv-notice]')
    expect(note.text()).toContain('共 1,000 行')
    expect(note.text()).toContain('只导出了前 250 行')
    expect(note.classes()).toContain('danger-text')
  })

  it('shows the error and makes no file when a page fails', async () => {
    let n = 0
    const fn = vi.fn(async () => {
      if (++n === 2) throw new Error('服务暂时不可用')
      return { items: Array.from({ length: 100 }, (_, i) => ({ id: i })), total: 300 }
    })
    mountPanel({ fetchPage: fn })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect($('[data-csv-error]').text()).toBe('服务暂时不可用')
    expect(downloads).toHaveLength(0)
    // and it can be tried again
    expect($('[data-csv-run]').attributes('disabled')).toBeUndefined()
  })

  it('a request the router cancelled shows no error', async () => {
    const err = Object.assign(new Error('cancelled'), { aborted: true })
    mountPanel({ fetchPage: vi.fn(async () => { throw err }) })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect($('[data-csv-error]').exists()).toBe(false)
    expect(downloads).toHaveLength(0)
  })

  it('shows progress, locks the form while running and can be cancelled', async () => {
    const releases = []
    const fn = vi.fn((req) => new Promise((resolve) => {
      releases.push(() => resolve({ items: Array.from({ length: 100 }, (_, i) => ({ id: (req.page - 1) * 100 + i })), total: 500 }))
    }))
    mountPanel({ fetchPage: fn })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    expect($('[data-csv-run]').text()).toContain('导出中')
    expect($('[data-csv-run]').attributes('disabled')).toBeDefined()
    expect($('[data-csv-from]').attributes('disabled')).toBeDefined()
    expect($('[data-csv-cancel]').exists()).toBe(true)

    releases[0]()
    await flushPromises()
    expect($('[data-csv-progress]').text()).toContain('已读取 100 / 500 行')

    await $('[data-csv-cancel]').trigger('click')
    releases[1]()
    await flushPromises()
    expect(fn).toHaveBeenCalledTimes(2) // no third page after the cancel
    expect(downloads).toHaveLength(0)
    expect($('[data-csv-notice]').text()).toContain('已取消')
    expect($('[data-csv-cancel]').exists()).toBe(false)
  })

  it('a second click while it runs does not start a second export', async () => {
    let release
    const fn = vi.fn(() => new Promise((resolve) => { release = () => resolve({ items: [{ id: 1 }], total: 1 }) }))
    mountPanel({ fetchPage: fn })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await $('[data-csv-run]').trigger('click')
    await $('[data-csv-from]').trigger('keydown.enter')
    release()
    await flushPromises()
    expect(fn).toHaveBeenCalledTimes(1)
    expect(downloads).toHaveLength(1)
  })

  it('仅导出当前页 still exports the rows on screen, without a date in the name', async () => {
    const b = backend(500)
    mountPanel({ fetchPage: b.fn })
    await openPanel()
    await setDates('2026-11-04', '2026-11-05')
    expect($('[data-csv-page]').text()).toContain('2 行')
    await $('[data-csv-page]').trigger('click')
    expect(b.fn).not.toHaveBeenCalled()
    expect(downloads).toEqual([{ base: '审计', columns, rows: [{ id: 1 }, { id: 2 }] }])
  })

  it('has no current-page button when the page shows nothing', async () => {
    mountPanel({ fetchPage: backend(1).fn, rows: [] })
    await openPanel()
    expect($('[data-csv-page]').exists()).toBe(false)
  })

  it('closes on Escape and on a click outside, but not while it is running', async () => {
    mountPanel({ fetchPage: backend(1).fn })
    await openPanel()
    await $('[data-csv-panel]').trigger('keydown.esc')
    expect($('[data-csv-panel]').exists()).toBe(false)

    await openPanel()
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flushPromises()
    expect($('[data-csv-panel]').exists()).toBe(false)

    // a click inside does not close it
    await openPanel()
    $('[data-csv-panel]').element.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flushPromises()
    expect($('[data-csv-panel]').exists()).toBe(true)

    // while running, neither closes it
    let release
    const fn = vi.fn(() => new Promise((resolve) => { release = () => resolve({ items: [{ id: 1 }], total: 1 }) }))
    await wrapper.setProps({ fetchPage: fn })
    await $('[data-csv-run]').trigger('click')
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await $('[data-csv-panel]').trigger('keydown.esc')
    await $('[data-csv-close]').trigger('click')
    expect($('[data-csv-panel]').exists()).toBe(true)
    release()
    await flushPromises()
    await $('[data-csv-close]').trigger('click')
    expect($('[data-csv-panel]').exists()).toBe(false)
  })

  it('stops reading when it is removed from the page', async () => {
    let release
    const fn = vi.fn(() => new Promise((resolve) => { release = () => resolve({ items: Array.from({ length: 100 }, (_, i) => ({ id: i })), total: 500 }) }))
    mountPanel({ fetchPage: fn })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    wrapper.unmount()
    wrapper = null
    release()
    await flushPromises()
    expect(fn).toHaveBeenCalledTimes(1)
    expect(downloads).toHaveLength(0)
  })

  it('reopening clears the old messages', async () => {
    mountPanel({ fetchPage: backend(0).fn })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect($('[data-csv-notice]').exists()).toBe(true)
    await $('[data-csv-close]').trigger('click')
    await openPanel()
    expect($('[data-csv-notice]').exists()).toBe(false)
  })
})

describe('with asyncKind (the server builds the whole file)', () => {
  it('posts the filters and downloads that task, without walking the list', async () => {
    exportApi.createExport.mockResolvedValue({ id: 9, status: 'succeeded', row_count: 25 })
    exportApi.downloadExport.mockResolvedValue(undefined)
    const fetchPage = vi.fn()
    const exportFilters = vi.fn((win) => ({ q: 'exp-keep', from: win.from || '', to: win.to || '' }))
    mountPanel({ fetchPage, asyncKind: 'tenant', exportFilters })
    await openPanel()
    expect($('[data-csv-hint]').text()).toContain('一次最多 100,000 行')
    await setDates('2026-10-10', '2026-10-10')
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect(fetchPage).not.toHaveBeenCalled()
    expect(downloads).toHaveLength(0)
    const body = exportApi.createExport.mock.calls[0][0]
    expect(body.kind).toBe('tenant')
    expect(body.filters.q).toBe('exp-keep')
    expect(body.filters.from).toBeTruthy()
    expect(body.filters.to > body.filters.from).toBe(true)
    expect(exportApi.downloadExport).toHaveBeenCalledWith(9)
    expect($('[data-csv-notice]').text()).toContain('已导出 25 行')
  })

  it('polls a pending task and then downloads the same id', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      exportApi.createExport.mockResolvedValue({ id: 4, status: 'pending', row_count: 0 })
      exportApi.getExport.mockResolvedValue({ id: 4, status: 'succeeded', row_count: 3 })
      exportApi.downloadExport.mockResolvedValue(undefined)
      const fetchPage = vi.fn()
      mountPanel({ fetchPage, asyncKind: 'audit', exportFilters: () => ({ action: 'x' }) })
      await openPanel()
      const pending = $('[data-csv-run]').trigger('click')
      await vi.advanceTimersByTimeAsync(800)
      await pending
      expect(exportApi.getExport).toHaveBeenCalledWith(4)
      expect(exportApi.downloadExport).toHaveBeenCalledWith(4)
      expect(fetchPage).not.toHaveBeenCalled()
      expect($('[data-csv-notice]').text()).toContain('已导出 3 行')
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows the server message when the export cannot be saved', async () => {
    const err = Object.assign(new Error('对象存储未配置，无法保存导出文件'), { code: 'OBJECT_STORE_NOT_CONFIGURED' })
    exportApi.createExport.mockRejectedValue(err)
    mountPanel({ fetchPage: vi.fn(), asyncKind: 'tenant', exportFilters: () => ({}) })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    const text = $('[data-csv-error]').text()
    expect(text).toContain('对象存储未配置，无法保存导出文件')
    expect(text).toContain('部署里还没有配置对象存储')
    expect(downloads).toHaveLength(0)
    expect(exportApi.downloadExport).not.toHaveBeenCalled()
  })

  it('a cancelled request shows no error', async () => {
    const err = Object.assign(new Error('请求已取消'), { aborted: true, cancelled: true })
    exportApi.createExport.mockRejectedValue(err)
    mountPanel({ fetchPage: vi.fn(), asyncKind: 'tenant', exportFilters: () => ({}) })
    await openPanel()
    await $('[data-csv-run]').trigger('click')
    await flushPromises()
    expect($('[data-csv-error]').exists()).toBe(false)
    expect(downloads).toHaveLength(0)
  })

  it('仅导出当前页 still exports the rows on screen', async () => {
    mountPanel({ fetchPage: vi.fn(), asyncKind: 'tenant', exportFilters: () => ({ q: 'a' }) })
    await openPanel()
    await $('[data-csv-page]').trigger('click')
    expect(downloads).toHaveLength(1)
    expect(downloads[0].rows).toEqual([{ id: 1 }, { id: 2 }])
    expect(exportApi.createExport).not.toHaveBeenCalled()
  })
})
