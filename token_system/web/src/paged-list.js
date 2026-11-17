// Pure helpers of the server-paged lists (batch 3B). The backend contract is in
// the optimization plan, section 12 (batch 3A):
//   GET <list>?page=&page_size=&q=&sort=&order=  ->  { items, total, page, page_size }
// A request without `page` still returns the old, unpaged shape; every helper
// here always sends `page`, so the list is paged.

export const DEFAULT_PAGE_SIZE = 20
export const MAX_PAGE_SIZE = 100

function whole(value, fallback) {
  const n = Math.floor(Number(value))
  return Number.isFinite(n) ? n : fallback
}

// pagerState works out everything the pager needs. It never returns a page
// outside 1..pages, so a stale page number (the list shrank) shows the last page
// instead of "page 7 / 3".
export function pagerState({ page = 1, total = 0, pageSize = DEFAULT_PAGE_SIZE } = {}) {
  const size = Math.max(1, whole(pageSize, DEFAULT_PAGE_SIZE))
  const count = Math.max(0, whole(total, 0))
  const pages = Math.max(1, Math.ceil(count / size))
  const current = Math.min(Math.max(1, whole(page, 1)), pages)
  return {
    page: current,
    pages,
    total: count,
    pageSize: size,
    from: count === 0 ? 0 : (current - 1) * size + 1,
    to: Math.min(count, current * size),
    hasPrev: current > 1,
    hasNext: current < pages,
  }
}

// lastPage is the page to fall back to when the current one came back empty
// although the list still has rows (the last row of the last page was removed).
export function lastPage(total, pageSize) {
  return pagerState({ page: Number.MAX_SAFE_INTEGER, total, pageSize }).page
}

// nextSort cycles one column: first click ascending, second descending, third
// back to the server's default order.
export function nextSort(current, key) {
  const sort = current?.sort || ''
  const order = current?.order === 'desc' ? 'desc' : 'asc'
  if (sort !== key) return { sort: key, order: 'asc' }
  if (order === 'asc') return { sort: key, order: 'desc' }
  return { sort: '', order: '' }
}

// listParams builds the query object for one request. Empty filters and an empty
// search are left out, `order` is only sent together with a `sort`.
export function listParams({ page = 1, pageSize = DEFAULT_PAGE_SIZE, q = '', sort = '', order = '', filters = {} } = {}) {
  const params = {}
  for (const [key, value] of Object.entries(filters || {})) {
    if (value === undefined || value === null || value === '') continue
    params[key] = value
  }
  params.page = Math.max(1, whole(page, 1))
  params.page_size = Math.min(MAX_PAGE_SIZE, Math.max(1, whole(pageSize, DEFAULT_PAGE_SIZE)))
  const text = String(q || '').trim()
  if (text) params.q = text
  if (sort) {
    params.sort = sort
    params.order = order === 'desc' ? 'desc' : 'asc'
  }
  return params
}

// normalizePage reads a list response. An unpaged answer (an array, or a body
// without `total`, as an old backend or a test double gives) is shown as a single
// page with every row.
export function normalizePage(data, requested = {}) {
  const items = Array.isArray(data?.items) ? data.items : (Array.isArray(data) ? data : [])
  const total = Number.isFinite(Number(data?.total)) && data?.total !== null && data?.total !== '' ? Math.max(0, Math.floor(Number(data.total))) : items.length
  const pageSize = whole(data?.page_size, 0) > 0 ? whole(data.page_size, DEFAULT_PAGE_SIZE) : (requested.pageSize || DEFAULT_PAGE_SIZE)
  return { items, total, pageSize }
}

// visibleColumns drops the columns the user switched off. A column that is not
// `optional` cannot be hidden.
export function visibleColumns(columns, hidden) {
  const off = hidden instanceof Set ? hidden : new Set(hidden || [])
  return (columns || []).filter((c) => !(c.optional && off.has(c.key)))
}

// sortKeyOf is the value sent as `sort` for a column, or '' if the column cannot
// be sorted on the server.
export function sortKeyOf(column) {
  if (!column || !column.sortable) return ''
  return column.sortKey || column.key
}
