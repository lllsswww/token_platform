import { reactive } from 'vue'
import { DEFAULT_PAGE_SIZE, lastPage, listParams, nextSort, normalizePage, pagerState } from '../paged-list'

// usePagedList is the state of one server-paged table (batch 3B): page, search,
// sort, page-level filters, and the loading / error / empty states, with the
// request bookkeeping done once.
//
//   const list = usePagedList((params) => api.listTenants(params))
//   onMounted(() => list.load())
//   <DataTable :columns="columns" v-bind="list.bind" @page="list.goPage"
//              @sort="list.sortBy" @search="list.search" @retry="list.reload" />
//
// fetcher gets { page, page_size, q?, sort?, order?, ...filters } and returns the
// response of a paged list ({ items, total, page, page_size }).
//
//   list.filters      page-level filters (a status select); change them and call
//                     list.refilter() to go back to page 1
//   list.reload()     load again, same page (after a save or a delete)
//   list.reset()      clear search, sort and filters
//
// Only the newest request may write the state, so a slow answer to a page the
// user already left is dropped. A request the router cancelled (err.aborted)
// leaves the state as it was and shows no error. A failed refresh keeps the rows
// on screen under the error line.
export function usePagedList(fetcher, options = {}) {
  const initialFilters = { ...(options.filters || {}) }
  const initialSort = { sort: options.sort || '', order: options.order || '' }
  let seq = 0

  const list = reactive({
    items: [],
    total: 0,
    page: 1,
    pageSize: options.pageSize || DEFAULT_PAGE_SIZE,
    q: '',
    sort: initialSort.sort,
    order: initialSort.order,
    filters: { ...initialFilters },
    loading: false,
    loaded: false,
    error: '',

    get params() {
      return listParams({
        page: list.page,
        pageSize: list.pageSize,
        q: list.q,
        sort: list.sort,
        order: list.order,
        filters: list.filters,
      })
    },

    get pager() {
      return pagerState({ page: list.page, total: list.total, pageSize: list.pageSize })
    },

    get filtered() {
      return list.q !== '' || (typeof options.isFiltered === 'function' && options.isFiltered(list.filters) === true)
    },

    // what a DataTable needs, to spread with v-bind
    get bind() {
      return {
        rows: list.items,
        total: list.total,
        page: list.page,
        pageSize: list.pageSize,
        sort: list.sort,
        order: list.order,
        q: list.q,
        loading: list.loading,
        loaded: list.loaded,
        error: list.error,
        filtered: list.filtered,
      }
    },

    async load(opts = {}) {
      const mine = ++seq
      list.loading = true
      if (!opts.keepError) list.error = ''
      const asked = { page: list.page, pageSize: list.pageSize }
      try {
        const data = await fetcher(list.params)
        if (mine !== seq) return
        const got = normalizePage(data, asked)
        list.items = got.items
        list.total = got.total
        list.pageSize = got.pageSize
        list.loaded = true
        list.error = ''
        list.loading = false
        // the page is past the end (the last row was removed): show the last page
        if (got.items.length === 0 && got.total > 0 && list.page > 1) {
          list.page = lastPage(got.total, got.pageSize)
          await list.load({ keepError: true })
        }
      } catch (e) {
        if (mine !== seq) return
        list.loading = false
        if (e?.aborted === true) return
        list.error = e?.message || '加载失败'
      }
    },

    reload() {
      return list.load()
    },

    // One page of the SAME list (same search, sort and filters, but not the page
    // on screen) for a creation-time window. It is what the CSV export walks, see
    // CsvExportButton; it returns the raw response and leaves the table's own
    // state (rows, page, loading, error) untouched.
    fetchRange({ page = 1, pageSize, from, to } = {}) {
      const params = listParams({
        page,
        pageSize: pageSize || list.pageSize,
        q: list.q,
        sort: list.sort,
        order: list.order,
        filters: list.filters,
      })
      if (from) params.from = from
      if (to) params.to = to
      return fetcher(params)
    },

    goPage(n) {
      const target = pagerState({ page: n, total: list.total, pageSize: list.pageSize }).page
      if (target === list.page && list.loaded) return Promise.resolve()
      list.page = target
      return list.load()
    },

    search(text) {
      const next = String(text ?? '').trim()
      if (next === list.q && list.loaded && !list.error) return Promise.resolve()
      list.q = next
      list.page = 1
      return list.load()
    },

    sortBy(arg) {
      const next = typeof arg === 'string'
        ? nextSort({ sort: list.sort, order: list.order }, arg)
        : { sort: arg?.sort || '', order: arg?.order || '' }
      list.sort = next.sort
      list.order = next.order
      list.page = 1
      return list.load()
    },

    // a page-level filter changed: back to page 1
    refilter() {
      list.page = 1
      return list.load()
    },

    reset() {
      list.q = ''
      list.sort = initialSort.sort
      list.order = initialSort.order
      list.filters = { ...initialFilters }
      list.page = 1
      return list.load()
    },
  })

  return list
}
