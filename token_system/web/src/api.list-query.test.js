import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, listQuery } from './api'

let fetchMock
beforeEach(() => {
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [] }), { status: 200 }))
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => {
  vi.unstubAllGlobals()
})

const lastUrl = () => String(fetchMock.mock.calls.at(-1)[0])

describe('listQuery', () => {
  it('is empty without params', () => {
    expect(listQuery()).toBe('')
    expect(listQuery(null)).toBe('')
    expect(listQuery('')).toBe('')
    expect(listQuery({})).toBe('')
  })
  it('passes a ready-made string through, dropping a leading ?', () => {
    expect(listQuery('page=2&q=a')).toBe('page=2&q=a')
    expect(listQuery('?page=2')).toBe('page=2')
  })
  it('encodes an object and drops empty values', () => {
    expect(listQuery({ page: 1, page_size: 20, q: '', sort: undefined, order: null })).toBe('page=1&page_size=20')
    expect(listQuery({ q: 'a b&c=%_' })).toBe('q=a+b%26c%3D%25_')
    expect(listQuery({ page: 0 })).toBe('page=0')
  })
})

describe('list functions', () => {
  const cases = [
    ['listTenants', '/api/v1/tenants'],
    ['listChannels', '/api/v1/channels'],
    ['listRoutes', '/api/v1/routes'],
    ['listUsers', '/api/v1/iam/users'],
    ['listComputePools', '/api/v1/compute/pools'],
    ['listComputeInstances', '/api/v1/compute/instances'],
    ['listReconTickets', '/api/v1/recon-tickets'],
  ]
  for (const [fn, path] of cases) {
    it(`${fn} keeps the unpaged URL without arguments`, async () => {
      await api[fn]()
      expect(lastUrl()).toBe(path)
    })
    it(`${fn} takes an object or a string`, async () => {
      await api[fn]({ page: 2, page_size: 50, q: 'x_y', sort: 'name', order: 'desc' })
      expect(lastUrl()).toBe(`${path}?page=2&page_size=50&q=x_y&sort=name&order=desc`)
      await api[fn]('page=3')
      expect(lastUrl()).toBe(`${path}?page=3`)
    })
  }

  it('listTokens: status filter and paging combine, "all" adds nothing', async () => {
    await api.listTokens()
    expect(lastUrl()).toBe('/api/v1/tokens')
    await api.listTokens('all')
    expect(lastUrl()).toBe('/api/v1/tokens')
    await api.listTokens('active')
    expect(lastUrl()).toBe('/api/v1/tokens?status=active')
    await api.listTokens('active', { page: 1, q: 'k' })
    expect(lastUrl()).toBe('/api/v1/tokens?status=active&page=1&q=k')
    await api.listTokens('all', 'page=2')
    expect(lastUrl()).toBe('/api/v1/tokens?page=2')
  })
})
