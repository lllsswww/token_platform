async function request(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    headers: {
      'Content-Type': 'application/json',
      ...(opts.headers || {}),
    },
  })
  if (res.status === 204) return null
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const msg = typeof data.error === 'string' ? data.error : data.error?.message || res.statusText
    throw new Error(msg)
  }
  return data
}

export const api = {
  listChannels: () => request('/api/v1/channels'),
  createChannel: (body) => request('/api/v1/channels', { method: 'POST', body: JSON.stringify(body) }),
  updateChannel: (id, body) => request(`/api/v1/channels/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteChannel: (id) => request(`/api/v1/channels/${id}`, { method: 'DELETE' }),
  listRoutes: () => request('/api/v1/routes'),
  createRoute: (body) => request('/api/v1/routes', { method: 'POST', body: JSON.stringify(body) }),
  updateRoute: (id, body) => request(`/api/v1/routes/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRoute: (id) => request(`/api/v1/routes/${id}`, { method: 'DELETE' }),
  listTenants: () => request('/api/v1/tenants'),
  createTenant: (body) => request('/api/v1/tenants', { method: 'POST', body: JSON.stringify(body) }),
  updateTenant: (id, body) => request(`/api/v1/tenants/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  // Ops default: omit status (all). Tenant console should pass status: 'active'.
  listTokens: (status) => {
    const q = status && status !== 'all' ? `?status=${encodeURIComponent(status)}` : ''
    return request(`/api/v1/tokens${q}`)
  },
  createToken: (body) => request('/api/v1/tokens', { method: 'POST', body: JSON.stringify(body) }),
  revokeToken: (id) => request(`/api/v1/tokens/${id}/revoke`, { method: 'POST' }),
}

export const gatewayURL = import.meta.env.VITE_GATEWAY_URL || 'http://127.0.0.1:8080'
