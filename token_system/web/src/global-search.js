// Pure parts of the Ctrl+K quick search (batch 4C): ranking pages, recognising a
// request id, and turning tenants / SKUs into router locations.

const REQUEST_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$/

// A request id has no spaces, at least 8 characters and (to stay out of the way
// of ordinary words) at least one digit or one of "-_.".
export function looksLikeRequestID(text) {
  const t = String(text || '').trim()
  return REQUEST_ID.test(t) && /[0-9._-]/.test(t)
}

function norm(text) {
  return String(text || '').toLowerCase()
}

// scorePage: how well a page answers the query. 0 = not at all.
//   name equals 100, starts with 80, contains 60; group 30; path 40; blurb 10.
export function scorePage(page, query, portal = false) {
  const q = norm(query).trim()
  if (!q) return 1
  const name = norm(portal ? page.portalName || page.name : page.name)
  const alias = norm(page.name)
  let score = 0
  for (const n of new Set([name, alias])) {
    if (n === q) score = Math.max(score, 100)
    else if (n.startsWith(q)) score = Math.max(score, 80)
    else if (n.includes(q)) score = Math.max(score, 60)
  }
  if (norm(page.path).includes(q)) score = Math.max(score, 40)
  if (norm(portal ? page.portalGroup : page.group).includes(q)) score = Math.max(score, 30)
  if (norm(page.blurb).includes(q)) score = Math.max(score, 10)
  return score
}

// rankPages: the pages that match, best first (ties keep menu order). An empty
// query lists the menu pages in menu order, so the box is useful the moment it
// opens.
export function rankPages(query, pages, { portal = false, limit = 8 } = {}) {
  const q = String(query || '').trim()
  const rows = []
  pages.forEach((page, index) => {
    if (!q && page.menu === false) return
    const score = scorePage(page, q, portal)
    if (score > 0) rows.push({ page, score, index })
  })
  rows.sort((a, b) => b.score - a.score || a.index - b.index)
  return rows.slice(0, limit).map((r) => pageResult(r.page, portal))
}

export function pageResult(page, portal = false) {
  return {
    id: `page:${page.path}`,
    kind: 'page',
    title: portal ? page.portalName || page.name : page.name,
    sub: (portal ? page.portalGroup : page.group) || '',
    to: page.path,
  }
}

export function tenantResult(tenant) {
  const name = tenant.name || `#${tenant.id}`
  return {
    id: `tenant:${tenant.id}`,
    kind: 'tenant',
    title: name,
    sub: `租户 #${tenant.id}${tenant.status && tenant.status !== 'active' ? ` · ${tenant.status}` : ''}`,
    to: { path: '/tenants', query: { q: name } },
  }
}

// A SKU result opens the shelf already filtered to it. An off-sale SKU needs the
// off-sale filter, or the shelf would show nothing.
export function skuResult(sku) {
  const query = { q: sku.sku_code }
  if (sku.status && sku.status !== 'on_sale') query.status = 'off_sale'
  return {
    id: `sku:${sku.id}`,
    kind: 'sku',
    title: sku.name || sku.sku_code,
    sub: `商品 ${sku.sku_code}${sku.status && sku.status !== 'on_sale' ? ' · 已下架' : ''}`,
    to: { path: '/catalog', query },
  }
}

export function requestResult(requestId) {
  return {
    id: `request:${requestId}`,
    kind: 'request',
    title: `按请求编号排查 ${requestId}`,
    sub: '请求排查',
    to: { path: '/traces', query: { request_id: requestId } },
  }
}

// matchSKUs: SKUs whose code or name contains the query. Token SKUs are not on
// the shelf (the shelf hides them), so they are not offered either.
export function matchSKUs(skus, query, limit = 5) {
  const q = norm(query).trim()
  if (!q) return []
  const out = []
  for (const sku of skus || []) {
    if (sku.resource_type === 'token') continue
    if (norm(sku.sku_code).includes(q) || norm(sku.name).includes(q)) {
      out.push(sku)
      if (out.length >= limit) break
    }
  }
  return out
}

export const KIND_LABEL = { page: '页面', tenant: '租户', sku: '商品', request: '请求' }

// moveSelection: arrow keys, wrapping at both ends.
export function moveSelection(index, delta, count) {
  if (count <= 0) return -1
  if (index < 0) return delta > 0 ? 0 : count - 1
  return (index + delta + count) % count
}
