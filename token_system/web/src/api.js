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
    if (res.status === 401 && path !== '/api/v1/auth/login' && path !== '/api/v1/auth/me' && path !== '/api/v1/auth/methods') {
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
  authMethods: () => request('/api/v1/auth/methods'),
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
  suspendTenant: (id) => request(`/api/v1/tenants/${id}/suspend`, { method: 'POST', body: '{}' }),
  unsuspendTenant: (id) => request(`/api/v1/tenants/${id}/unsuspend`, { method: 'POST', body: '{}' }),
  updateTenantBilling: (id, body) => request(`/api/v1/tenants/${id}/billing`, { method: 'PUT', body: JSON.stringify(body) }),
  listTokens: (status) => {
    const q = status && status !== 'all' ? `?status=${encodeURIComponent(status)}` : ''
    return request(`/api/v1/tokens${q}`)
  },
  createToken: (body) => request('/api/v1/tokens', { method: 'POST', body: JSON.stringify(body) }),
  updateToken: (id, body) => request(`/api/v1/tokens/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  revokeToken: (id) => request(`/api/v1/tokens/${id}/revoke`, { method: 'POST' }),
  freezeToken: (id) => request(`/api/v1/tokens/${id}/freeze`, { method: 'POST' }),
  unfreezeToken: (id) => request(`/api/v1/tokens/${id}/unfreeze`, { method: 'POST' }),
  rotateToken: (id) => request(`/api/v1/tokens/${id}/rotate`, { method: 'POST' }),
  blacklistToken: (id, body) => request(`/api/v1/tokens/${id}/blacklist`, { method: 'POST', body: JSON.stringify(body || {}) }),
  listTokenBlacklist: () => request('/api/v1/token-blacklist'),
  addTokenBlacklist: (body) => request('/api/v1/token-blacklist', { method: 'POST', body: JSON.stringify(body) }),
  deleteTokenBlacklist: (id) => request(`/api/v1/token-blacklist/${id}`, { method: 'DELETE' }),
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
  listIdPs: () => request('/api/v1/iam/idps'),
  createIdP: (body) => request('/api/v1/iam/idps', { method: 'POST', body: JSON.stringify(body) }),
  updateIdP: (id, body) => request(`/api/v1/iam/idps/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteIdP: (id) => request(`/api/v1/iam/idps/${id}`, { method: 'DELETE' }),
  listRateLimits: () => request('/api/v1/rate-limits'),
  createRateLimit: (body) => request('/api/v1/rate-limits', { method: 'POST', body: JSON.stringify(body) }),
  updateRateLimit: (id, body) => request(`/api/v1/rate-limits/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRateLimit: (id) => request(`/api/v1/rate-limits/${id}`, { method: 'DELETE' }),
  listQuotas: () => request('/api/v1/quotas'),
  createQuota: (body) => request('/api/v1/quotas', { method: 'POST', body: JSON.stringify(body) }),
  updateQuota: (id, body) => request(`/api/v1/quotas/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteQuota: (id) => request(`/api/v1/quotas/${id}`, { method: 'DELETE' }),
  listValidatePolicies: () => request('/api/v1/validate-policies'),
  createValidatePolicy: (body) => request('/api/v1/validate-policies', { method: 'POST', body: JSON.stringify(body) }),
  updateValidatePolicy: (id, body) => request(`/api/v1/validate-policies/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteValidatePolicy: (id) => request(`/api/v1/validate-policies/${id}`, { method: 'DELETE' }),
  listSafetyWordlists: () => request('/api/v1/safety/wordlists'),
  createSafetyWordlist: (body) => request('/api/v1/safety/wordlists', { method: 'POST', body: JSON.stringify(body) }),
  updateSafetyWordlist: (id, body) => request(`/api/v1/safety/wordlists/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSafetyWordlist: (id) => request(`/api/v1/safety/wordlists/${id}`, { method: 'DELETE' }),
  listSafetyWords: (id) => request(`/api/v1/safety/wordlists/${id}/words`),
  addSafetyWords: (id, body) => request(`/api/v1/safety/wordlists/${id}/words`, { method: 'POST', body: JSON.stringify(body) }),
  updateSafetyWord: (id, body) => request(`/api/v1/safety/words/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSafetyWord: (id) => request(`/api/v1/safety/words/${id}`, { method: 'DELETE' }),
  listSafetyRules: () => request('/api/v1/safety/rules'),
  createSafetyRule: (body) => request('/api/v1/safety/rules', { method: 'POST', body: JSON.stringify(body) }),
  updateSafetyRule: (id, body) => request(`/api/v1/safety/rules/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSafetyRule: (id) => request(`/api/v1/safety/rules/${id}`, { method: 'DELETE' }),
  listSafetyHits: (qs) => request(`/api/v1/safety/hits${qs ? '?' + qs : ''}`),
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
  listAccounts: (qs) => request(`/api/v1/accounts${qs ? '?' + qs : ''}`),
  getAccount: (id) => request(`/api/v1/accounts/${id}`),
  updateAccountCredit: (id, body) => request(`/api/v1/accounts/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  testTopup: (id, body) => request(`/api/v1/accounts/${id}/test-topup`, { method: 'POST', body: JSON.stringify(body) }),
  listLedger: (qs) => request(`/api/v1/ledger${qs ? '?' + qs : ''}`),
  listHolds: (qs) => request(`/api/v1/holds${qs ? '?' + qs : ''}`),
  listAnomalies: (qs) => request(`/api/v1/billing/anomalies${qs ? '?' + qs : ''}`),
  listTopups: (qs) => request(`/api/v1/billing/topups${qs ? '?' + qs : ''}`),
  listPrices: (qs) => request(`/api/v1/price-plans${qs ? '?' + qs : ''}`),
  createPrice: (body) => request('/api/v1/price-plans', { method: 'POST', body: JSON.stringify(body) }),
  updatePrice: (id, body) => request(`/api/v1/price-plans/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  publishPrice: (id, body) => request(`/api/v1/price-plans/${id}/publish`, { method: 'POST', body: JSON.stringify(body || {}) }),
  retirePrice: (id) => request(`/api/v1/price-plans/${id}/retire`, { method: 'POST', body: '{}' }),
  restorePrice: (id) => request(`/api/v1/price-plans/${id}/restore`, { method: 'POST', body: '{}' }),
  deletePrice: (id) => request(`/api/v1/price-plans/${id}`, { method: 'DELETE' }),
  listRecharges: (qs) => request(`/api/v1/recharges${qs ? '?' + qs : ''}`),
  createRecharge: (body) => request('/api/v1/recharges', { method: 'POST', body: JSON.stringify(body) }),
  confirmRecharge: (no) => request(`/api/v1/recharges/${encodeURIComponent(no)}/confirm`, { method: 'POST', body: '{}' }),
  listPayments: (qs) => request(`/api/v1/payments${qs ? '?' + qs : ''}`),
  getPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}`),
  syncPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/sync`, { method: 'POST', body: '{}' }),
  refundPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/refund`, { method: 'POST', body: '{}' }),
  sandboxPay: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/sandbox-pay`, { method: 'POST', body: '{}' }),
  listOrders: (qs) => request(`/api/v1/orders${qs ? '?' + qs : ''}`),
  createOrder: (body) => request('/api/v1/orders', { method: 'POST', body: JSON.stringify(body) }),
  getOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}`),
  payOrder: (no, body) => request(`/api/v1/orders/${encodeURIComponent(no)}/pay`, { method: 'POST', body: JSON.stringify(body || {}) }),
  confirmOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}/confirm`, { method: 'POST', body: '{}' }),
  completeOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}/complete`, { method: 'POST', body: '{}' }),
  closeOrder: (no, body) => request(`/api/v1/orders/${encodeURIComponent(no)}/close`, { method: 'POST', body: JSON.stringify(body || {}) }),
  listBills: (qs) => request(`/api/v1/bills${qs ? '?' + qs : ''}`),
  billingGuide: (qs) => request(`/api/v1/billing-guide${qs ? '?' + qs : ''}`),
  listCredits: (qs) => request(`/api/v1/credits${qs ? '?' + qs : ''}`),
  grantCredit: (body) => request('/api/v1/credits', { method: 'POST', body: JSON.stringify(body) }),
  generateBill: (body) => request('/api/v1/bills', { method: 'POST', body: JSON.stringify(body) }),
  getBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}`),
  collectBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/collect`, { method: 'POST', body: '{}' }),
  markBillPaid: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/pay`, { method: 'POST', body: '{}' }),
  reconcileBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/reconcile`, { method: 'POST', body: '{}' }),
  listComputePools: () => request('/api/v1/compute/pools'),
  createComputePool: (body) => request('/api/v1/compute/pools', { method: 'POST', body: JSON.stringify(body) }),
  updateComputePool: (id, body) => request(`/api/v1/compute/pools/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listComputeInstances: (qs) => request(`/api/v1/compute/instances${qs ? '?' + qs : ''}`),
  allocateCompute: (body) => request('/api/v1/compute/instances', { method: 'POST', body: JSON.stringify(body) }),
  releaseCompute: (id) => request(`/api/v1/compute/instances/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  sampleCompute: () => request('/api/v1/compute/sample', { method: 'POST', body: '{}' }),
  listKnowledgeBases: (qs) => request(`/api/v1/knowledge-bases${qs ? '?' + qs : ''}`),
  getAIEntry: () => request('/api/v1/ai-entry'),
  getKnowledgeBase: (id) => request(`/api/v1/knowledge-bases/${id}`),
  createKnowledgeBase: (body) => request('/api/v1/knowledge-bases', { method: 'POST', body: JSON.stringify(body) }),
  updateKnowledgeBase: (id, body) => request(`/api/v1/knowledge-bases/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteKnowledgeBase: (id) => request(`/api/v1/knowledge-bases/${id}`, { method: 'DELETE' }),
  uploadKbDocument: (id, file) => upload(`/api/v1/knowledge-bases/${id}/documents`, file),
  reindexKbDocument: (id) => request(`/api/v1/kb-documents/${id}/reindex`, { method: 'POST', body: '{}' }),
  deleteKbDocument: (id) => request(`/api/v1/kb-documents/${id}`, { method: 'DELETE' }),
  presignKbDocument: (id) => request(`/api/v1/kb-documents/${id}/download`),
  listTools: (qs) => request(`/api/v1/tools${qs ? '?' + qs : ''}`),
  createTool: (body) => request('/api/v1/tools', { method: 'POST', body: JSON.stringify(body) }),
  updateTool: (id, body) => request(`/api/v1/tools/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listAgents: (qs) => request(`/api/v1/agents${qs ? '?' + qs : ''}`),
  getAgent: (id) => request(`/api/v1/agents/${id}`),
  createAgent: (body) => request('/api/v1/agents', { method: 'POST', body: JSON.stringify(body) }),
  updateAgent: (id, body) => request(`/api/v1/agents/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteAgent: (id) => request(`/api/v1/agents/${id}`, { method: 'DELETE' }),
  listSKUs: (qs) => request(`/api/v1/skus${qs ? '?' + qs : ''}`),
  createSKU: (body) => request('/api/v1/skus', { method: 'POST', body: JSON.stringify(body) }),
  updateSKU: (id, body) => request(`/api/v1/skus/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSKU: (id) => request(`/api/v1/skus/${id}`, { method: 'DELETE' }),
  previewPlan: (qs) => request(`/api/v1/catalog/preview${qs ? '?' + qs : ''}`),
  catalogTargets: () => request('/api/v1/catalog/targets'),
  listBundles: () => request('/api/v1/bundles'),
  createBundle: (body) => request('/api/v1/bundles', { method: 'POST', body: JSON.stringify(body) }),
  updateBundle: (id, body) => request(`/api/v1/bundles/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listSKUMappings: () => request('/api/v1/sku-mappings'),
  listProvisioning: (qs) => request(`/api/v1/provisioning${qs ? '?' + qs : ''}`),
  retryProvisioning: (id) => request(`/api/v1/provisioning/${encodeURIComponent(id)}/retry`, { method: 'POST', body: '{}' }),
  releaseProvisioning: (id) => request(`/api/v1/provisioning/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  listResources: (qs) => request(`/api/v1/resources${qs ? '?' + qs : ''}`),
  releaseResource: (id) => request(`/api/v1/resources/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  health: () => request('/api/v1/health'),
  getTrace: (id) => request(`/api/v1/traces/${encodeURIComponent(id)}`),
  listAlerts: () => request('/api/v1/alerts'),
  listAudit: (qs) => request(`/api/v1/audit${qs ? '?' + qs : ''}`),
}

async function upload(path, file) {
  const fd = new FormData()
  fd.append('file', file)
  const res = await fetch(path, { method: 'POST', body: fd, credentials: 'include' })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const msg = typeof data.error === 'string' ? data.error : data.error?.message || res.statusText
    const err = new Error(msg)
    err.status = res.status
    if (res.status === 401) window.dispatchEvent(new CustomEvent('cp:unauthorized'))
    throw err
  }
  return data
}

export const gatewayURL = import.meta.env.VITE_GATEWAY_URL || 'http://127.0.0.1:8080'
