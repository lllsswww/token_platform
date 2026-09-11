async function request(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...(opts.headers || {}),
    },
  })
  if (res.status === 204) return null
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const msg = typeof data.error === 'string' ? data.error : data.error?.message || res.statusText
    const err = new Error(msg)
    err.status = res.status
    if (res.status === 401 && path !== '/api/v1/auth/login' && path !== '/api/v1/auth/me') {
      window.dispatchEvent(new CustomEvent('cp:unauthorized'))
    }
    throw err
  }
  return data
}

export const api = {
  login: (body) => request('/api/v1/auth/login', { method: 'POST', body: JSON.stringify(body) }),
  logout: () => request('/api/v1/auth/logout', { method: 'POST' }),
  me: () => request('/api/v1/auth/me'),
  listChannels: () => request('/api/v1/channels'),
  createChannel: (body) => request('/api/v1/channels', { method: 'POST', body: JSON.stringify(body) }),
  updateChannel: (id, body) => request(`/api/v1/channels/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteChannel: (id) => request(`/api/v1/channels/${id}`, { method: 'DELETE' }),
  listRoutes: () => request('/api/v1/routes'),
  createRoute: (body) => request('/api/v1/routes', { method: 'POST', body: JSON.stringify(body) }),
  updateRoute: (id, body) => request(`/api/v1/routes/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRoute: (id) => request(`/api/v1/routes/${id}`, { method: 'DELETE' }),
  observeRouting: () => request('/api/v1/routing/observe'),
  listTenants: () => request('/api/v1/tenants'),
  createTenant: (body) => request('/api/v1/tenants', { method: 'POST', body: JSON.stringify(body) }),
  updateTenant: (id, body) => request(`/api/v1/tenants/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listTokens: (status) => {
    const q = status && status !== 'all' ? `?status=${encodeURIComponent(status)}` : ''
    return request(`/api/v1/tokens${q}`)
  },
  createToken: (body) => request('/api/v1/tokens', { method: 'POST', body: JSON.stringify(body) }),
  revokeToken: (id) => request(`/api/v1/tokens/${id}/revoke`, { method: 'POST' }),
  listUsers: () => request('/api/v1/iam/users'),
  createUser: (body) => request('/api/v1/iam/users', { method: 'POST', body: JSON.stringify(body) }),
  updateUser: (id, body) => request(`/api/v1/iam/users/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listRoles: () => request('/api/v1/iam/roles'),
  createRole: (body) => request('/api/v1/iam/roles', { method: 'POST', body: JSON.stringify(body) }),
  deleteRole: (id) => request(`/api/v1/iam/roles/${id}`, { method: 'DELETE' }),
  listCapabilities: () => request('/api/v1/iam/capabilities'),
  getRoleCapabilities: (id) => request(`/api/v1/iam/roles/${id}/capabilities`),
  putRoleCapabilities: (id, codes) => request(`/api/v1/iam/roles/${id}/capabilities`, {
    method: 'PUT',
    body: JSON.stringify({ codes }),
  }),
  listRateLimits: () => request('/api/v1/rate-limits'),
  createRateLimit: (body) => request('/api/v1/rate-limits', { method: 'POST', body: JSON.stringify(body) }),
  updateRateLimit: (id, body) => request(`/api/v1/rate-limits/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRateLimit: (id) => request(`/api/v1/rate-limits/${id}`, { method: 'DELETE' }),
  listQuotas: () => request('/api/v1/quotas'),
  createQuota: (body) => request('/api/v1/quotas', { method: 'POST', body: JSON.stringify(body) }),
  updateQuota: (id, body) => request(`/api/v1/quotas/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteQuota: (id) => request(`/api/v1/quotas/${id}`, { method: 'DELETE' }),
  admissionMeta: () => request('/api/v1/admission/meta'),
  getCounters: (qs) => request(`/api/v1/counters${qs ? '?' + qs : ''}`),
  listUsage: (qs) => request(`/api/v1/usage${qs ? '?' + qs : ''}`),
  getUsage: (id) => request(`/api/v1/usage/${encodeURIComponent(id)}`),
  meteringPipeline: () => request('/api/v1/metering/pipeline'),
  listMeteringRecords: (qs) => request(`/api/v1/metering/records${qs ? '?' + qs : ''}`),
  listMeteringRecordEvents: (id, qs) => request(`/api/v1/metering/records/${id}/events${qs ? '?' + qs : ''}`),
  listDeadLetters: (qs) => request(`/api/v1/metering/dead-letters${qs ? '?' + qs : ''}`),
  replayDeadLetter: (requestId) => request('/api/v1/metering/replay', {
    method: 'POST',
    body: JSON.stringify({ request_id: requestId }),
  }),
}

export const gatewayURL = import.meta.env.VITE_GATEWAY_URL || 'http://127.0.0.1:8080'
