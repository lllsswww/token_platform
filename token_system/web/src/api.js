import { forceReleasePath } from './force-release'

// Hooks that let the UI answer a step-up challenge from the server. Both return
// a promise: reauth() -> boolean (password confirmed), reason() -> string or ''
// (cancelled). Without hooks, the original error is thrown unchanged.
const hooks = { reauth: null, reason: null }

export function setApiHooks(next) {
  hooks.reauth = next?.reauth || null
  hooks.reason = next?.reason || null
}

// Timeouts: a read that takes longer than 15 s is almost always a stuck
// connection; a write may legitimately be slower (provisioning, payment), so it
// gets 60 s. Override per call with `{ timeout: ms }` (0 = no limit).
export const READ_TIMEOUT_MS = 15000
export const WRITE_TIMEOUT_MS = 60000
const RETRY_DELAY_MS = 300
const RETRYABLE_STATUS = [502, 503, 504]

// GET requests that belong to the page on screen. They are cancelled when the
// route changes (abortRouteRequests, called by the router). Writes are never
// cancelled: the server may already have done the work.
const routeRequests = new Map()

export function abortRouteRequests() {
  for (const [ctrl, state] of routeRequests) {
    state.routed = true
    ctrl.abort()
  }
  routeRequests.clear()
}

function failure(message, code, extra) {
  const err = new Error(message)
  err.status = 0
  err.code = code
  err.request_id = ''
  return Object.assign(err, extra)
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

// One round trip: timeout, cancellation and the JSON body. Returns { res, data }
// for any HTTP answer; throws a tagged Error when there was no answer at all.
async function attempt(path, opts, method) {
  // eslint-disable-next-line no-unused-vars -- noRetry is read by request(), not sent to fetch
  const { timeout, persist, noRetry, signal: outer, ...init } = opts
  const ctrl = new AbortController()
  const state = { timedOut: false, routed: false }
  const limit = timeout ?? (method === 'GET' ? READ_TIMEOUT_MS : WRITE_TIMEOUT_MS)
  let timer = null
  if (method === 'GET' && !persist) routeRequests.set(ctrl, state)
  if (limit > 0) {
    timer = setTimeout(() => {
      state.timedOut = true
      ctrl.abort()
    }, limit)
  }
  if (outer) {
    if (outer.aborted) ctrl.abort()
    else outer.addEventListener('abort', () => ctrl.abort(), { once: true })
  }
  try {
    const res = await fetch(path, {
      ...init,
      signal: ctrl.signal,
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        ...(opts.headers || {}),
      },
    })
    if (res.status === 204) return { res, data: null }
    const data = await res.json().catch(() => ({}))
    if (ctrl.signal.aborted) throw new DOMException('aborted', 'AbortError')
    return { res, data }
  } catch (e) {
    if (ctrl.signal.aborted || e?.name === 'AbortError') {
      if (state.timedOut) {
        const msg = method === 'GET' ? '请求超时，请稍后重试' : '请求超时，操作可能已经生效，请刷新确认后再重试'
        throw failure(msg, 'REQUEST_TIMEOUT', { timeout: true })
      }
      throw failure('请求已取消', 'REQUEST_ABORTED', { aborted: true, cancelled: true })
    }
    if (e instanceof TypeError) throw failure('网络连接失败，请检查网络后重试', 'NETWORK_ERROR', { network: true })
    throw e
  } finally {
    if (timer) clearTimeout(timer)
    routeRequests.delete(ctrl)
  }
}

export async function request(path, opts = {}, replayed = {}) {
  const method = String(opts.method || 'GET').toUpperCase()
  // Only an idempotent read is tried a second time, and only when there was no
  // answer (timeout, network) or a gateway-class answer.
  const canRetry = method === 'GET' && !opts.noRetry
  let out
  for (let tries = 1; ; tries++) {
    const again = canRetry && tries < 2
    try {
      out = await attempt(path, opts, method)
    } catch (e) {
      if (again && !e.aborted && (e.timeout || e.network)) {
        await sleep(RETRY_DELAY_MS)
        continue
      }
      throw e
    }
    if (again && RETRYABLE_STATUS.includes(out.res.status)) {
      await sleep(RETRY_DELAY_MS)
      continue
    }
    break
  }
  const { res, data } = out
  if (res.status === 204) return null
  if (!res.ok) {
    const msg = typeof data.error === 'string' ? data.error : data.error?.message || res.statusText
    const err = new Error(msg)
    err.status = res.status
    err.code = typeof data.code === 'string' ? data.code : ''
    err.request_id = typeof data.request_id === 'string' && data.request_id ? data.request_id : res.headers?.get?.('X-Request-Id') || ''
    // 403 (never 401): the session is fine, the user only has to prove who they are again.
    if (err.code === 'REAUTH_REQUIRED' && hooks.reauth && !replayed.reauth) {
      if (await hooks.reauth()) return request(path, opts, { ...replayed, reauth: true })
      err.cancelled = true
      throw err
    }
    if (err.code === 'REASON_REQUIRED' && hooks.reason && !replayed.reason) {
      const reason = await hooks.reason(msg)
      if (reason) {
        const headers = { ...(opts.headers || {}), 'X-Audit-Reason': encodeURIComponent(reason) }
        return request(path, { ...opts, headers }, { ...replayed, reason: true })
      }
      err.cancelled = true
      throw err
    }
    const publicAuth = ['/api/v1/auth/login', '/api/v1/auth/register', '/api/v1/auth/phone/status', '/api/v1/auth/sms/send', '/api/v1/auth/verify-email', '/api/v1/auth/password/forgot', '/api/v1/auth/password/reset', '/api/v1/auth/me', '/api/v1/auth/methods']
    if (data.code === 'PASSWORD_CHANGE_REQUIRED') {
      window.dispatchEvent(new CustomEvent('cp:password-required'))
    }
    const sessionEnded = res.status === 401 || data.code === 'ACCOUNT_DISABLED' || data.code === 'MEMBER_PENDING'
    if (sessionEnded && !publicAuth.includes(path)) {
      window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: data.code || '' }))
    }
    throw err
  }
  return data
}

// Query string for the list endpoints. Takes a ready-made string (with or
// without a leading '?') or a plain object; empty / undefined / null values are
// dropped. Paged calls pass { page, page_size, q, sort, order } — see README
// 8.2: without page the server returns the whole list as before.
export function listQuery(params) {
  if (!params) return ''
  if (typeof params === 'string') return params.replace(/^\?/, '')
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue
    sp.set(k, String(v))
  }
  return sp.toString()
}
const listPath = (path, params) => {
  const qs = listQuery(params)
  return qs ? `${path}?${qs}` : path
}

function fileNameFromDisposition(header) {
  const raw = String(header || '')
  const star = /filename\*=UTF-8''([^;]+)/i.exec(raw)
  if (star) {
    try {
      return decodeURIComponent(star[1])
    } catch {
      return ''
    }
  }
  const plain = /filename="([^"]+)"/.exec(raw)
  return plain ? plain[1] : ''
}

// The CSV is a file, so this does not go through request() (that always parses JSON).
async function saveExportFile(id) {
  const res = await fetch(`/api/v1/exports/${id}/file`, { credentials: 'include' })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    const msg = typeof data.error === 'string' ? data.error : '下载失败'
    const err = new Error(msg)
    err.status = res.status
    err.code = typeof data.code === 'string' ? data.code : ''
    err.request_id = typeof data.request_id === 'string' ? data.request_id : ''
    if (res.status === 401 || data.code === 'ACCOUNT_DISABLED' || data.code === 'MEMBER_PENDING') {
      window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: data.code || '' }))
    }
    throw err
  }
  const blob = await res.blob()
  const name = fileNameFromDisposition(res.headers.get('Content-Disposition')) || `export-${id}.csv`
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1500)
}

export const api = {
  login: (body) => request('/api/v1/auth/login', { method: 'POST', body: JSON.stringify(body) }),
  register: (body) => request('/api/v1/auth/register', { method: 'POST', body: JSON.stringify(body) }),
  phoneStatus: (phone) => request('/api/v1/auth/phone/status', { method: 'POST', body: JSON.stringify({ phone }) }),
  sendLoginCode: (phone, purpose) => request('/api/v1/auth/sms/send', { method: 'POST', body: JSON.stringify(purpose ? { phone, purpose } : { phone }) }),
  verifyEmail: (token) => request('/api/v1/auth/verify-email', { method: 'POST', body: JSON.stringify({ token }) }),
  resendVerify: () => request('/api/v1/auth/verify-email/resend', { method: 'POST', body: '{}' }),
  logout: () => request('/api/v1/auth/logout', { method: 'POST' }),
  reauth: (password) => request('/api/v1/auth/reauth', { method: 'POST', body: JSON.stringify({ password }) }),
  me: () => request('/api/v1/auth/me'),
  changePassword: (body) => request('/api/v1/auth/password', { method: 'POST', body: JSON.stringify(body) }),
  forgotPassword: (email) => request('/api/v1/auth/password/forgot', { method: 'POST', body: JSON.stringify({ email }) }),
  resetPassword: (body) => request('/api/v1/auth/password/reset', { method: 'POST', body: JSON.stringify(body) }),
  myLoginLog: (params) => request(listPath('/api/v1/auth/login-log', params)),
  authMethods: (entry) => request('/api/v1/auth/methods' + (entry ? `?entry=${encodeURIComponent(entry)}` : '')),
  listMembers: (tenantId) => request('/api/v1/members' + (tenantId ? `?tenant_id=${encodeURIComponent(tenantId)}` : '')),
  createSubAccount: (body) => request('/api/v1/members/sub-accounts', { method: 'POST', body: JSON.stringify(body) }),
  deleteSubAccount: (id) => request(`/api/v1/members/sub-accounts/${id}`, { method: 'DELETE' }),
  inviteMember: (body) => request('/api/v1/members/invites', { method: 'POST', body: JSON.stringify(body) }),
  listInvites: () => request('/api/v1/members/invites'),
  revokeInvite: (id) => request(`/api/v1/members/invites/${id}/revoke`, { method: 'POST', body: '{}' }),
  listMyInvites: () => request('/api/v1/me/invites'),
  acceptInvite: (body) => request('/api/v1/me/invites/accept', { method: 'POST', body: JSON.stringify(body) }),
  declineInvite: (body) => request('/api/v1/me/invites/decline', { method: 'POST', body: JSON.stringify(body) }),
  bindEnterpriseEmail: (email) => request('/api/v1/me/enterprise-email', { method: 'POST', body: JSON.stringify({ email }) }),
  setMemberStatus: (id, body) => request(`/api/v1/members/${id}/status`, { method: 'POST', body: JSON.stringify(body) }),
  listEmailDomains: () => request('/api/v1/email-domains'),
  createEmailDomain: (body) => request('/api/v1/email-domains', { method: 'POST', body: JSON.stringify(body) }),
  verifyEmailDomain: (token) => request('/api/v1/email-domains/verify', { method: 'POST', body: JSON.stringify({ token }) }),
  getKYC: () => request('/api/v1/kyc'),
  submitKYC: (body) => request('/api/v1/kyc', { method: 'POST', body: JSON.stringify(body) }),
  reviewKYC: (id, body) => request(`/api/v1/kyc/${id}/review`, { method: 'POST', body: JSON.stringify(body) }),
  confirmKYCPayment: (id, amount) => request(`/api/v1/kyc/${id}/payment`, { method: 'POST', body: JSON.stringify({ amount }) }),
  startFaceKYC: (id) => request(`/api/v1/kyc/${id}/face/start`, { method: 'POST', body: '{}' }),
  uploadKYCDocument: async (file, kind) => {
    const body = new FormData()
    body.append('file', file)
    body.append('kind', kind)
    const res = await fetch('/api/v1/kyc/documents', { method: 'POST', credentials: 'include', body })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      const err = new Error(typeof data.error === 'string' ? data.error : res.statusText)
      err.status = res.status
      err.code = typeof data.code === 'string' ? data.code : ''
      throw err
    }
    return data
  },
  corporatePay: (body) => request('/api/v1/payments/corporate', { method: 'POST', body: JSON.stringify(body) }),
  listChannelProviders: () => request('/api/v1/channel-providers'),
  testChannelProvider: (body) => request('/api/v1/channel-providers/test', { method: 'POST', body: JSON.stringify(body) }),
  connectChannel: (body) => request('/api/v1/channels/connect', { method: 'POST', body: JSON.stringify(body) }),
  listChannels: (params) => request(listPath('/api/v1/channels', params)),
  createChannel: (body) => request('/api/v1/channels', { method: 'POST', body: JSON.stringify(body) }),
  updateChannel: (id, body) => request(`/api/v1/channels/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteChannel: (id) => request(`/api/v1/channels/${id}`, { method: 'DELETE' }),
  listRoutes: (params) => request(listPath('/api/v1/routes', params)),
  createRoute: (body) => request('/api/v1/routes', { method: 'POST', body: JSON.stringify(body) }),
  updateRoute: (id, body) => request(`/api/v1/routes/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRoute: (id) => request(`/api/v1/routes/${id}`, { method: 'DELETE' }),
  listRoutePolicies: () => request('/api/v1/route-policies'),
  createRoutePolicy: (body) => request('/api/v1/route-policies', { method: 'POST', body: JSON.stringify(body) }),
  updateRoutePolicy: (id, body) => request(`/api/v1/route-policies/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteRoutePolicy: (id) => request(`/api/v1/route-policies/${id}`, { method: 'DELETE' }),
  listChannelCredentials: (id) => request(`/api/v1/channels/${id}/credentials`),
  createChannelCredential: (id, body) => request(`/api/v1/channels/${id}/credentials`, { method: 'POST', body: JSON.stringify(body) }),
  deleteChannelCredential: (id, slot) => request(`/api/v1/channels/${id}/credentials/${slot}`, { method: 'DELETE' }),
  observeRouting: () => request('/api/v1/routing/observe'),
  listTenants: (params) => request(listPath('/api/v1/tenants', params)),
  createTenant: (body) => request('/api/v1/tenants', { method: 'POST', body: JSON.stringify(body) }),
  attachTenantOwner: (id, body) => request(`/api/v1/tenants/${id}/owner`, { method: 'POST', body: JSON.stringify(body) }),
  ensureTenantAccount: (id) => request(`/api/v1/tenants/${id}/account`, { method: 'POST', body: '{}' }),
  updateTenant: (id, body) => request(`/api/v1/tenants/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  suspendTenant: (id) => request(`/api/v1/tenants/${id}/suspend`, { method: 'POST', body: '{}' }),
  deleteTenant: (id) => request(`/api/v1/tenants/${id}`, { method: 'DELETE' }),
  unsuspendTenant: (id) => request(`/api/v1/tenants/${id}/unsuspend`, { method: 'POST', body: '{}' }),
  updateTenantBilling: (id, body) => request(`/api/v1/tenants/${id}/billing`, { method: 'PUT', body: JSON.stringify(body) }),
  listTokens: (status, params) => {
    const sp = new URLSearchParams(status && status !== 'all' ? { status } : {})
    const extra = listQuery(params)
    if (extra) for (const [k, v] of new URLSearchParams(extra)) sp.set(k, v)
    const qs = sp.toString()
    return request(qs ? `/api/v1/tokens?${qs}` : '/api/v1/tokens')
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
  listIPBlacklist: () => request('/api/v1/ip-blacklist'),
  addIPBlacklist: (body) => request('/api/v1/ip-blacklist', { method: 'POST', body: JSON.stringify(body) }),
  deleteIPBlacklist: (id) => request(`/api/v1/ip-blacklist/${id}`, { method: 'DELETE' }),
  listUsers: (params) => request(listPath('/api/v1/iam/users', params)),
  createUser: (body) => request('/api/v1/iam/users', { method: 'POST', body: JSON.stringify(body) }),
  updateUser: (id, body) => request(`/api/v1/iam/users/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  resetUserPassword: (id, body) => request(`/api/v1/iam/users/${id}/reset-password`, { method: 'POST', body: JSON.stringify(body || {}) }),
  forceLogoutUser: (id) => request(`/api/v1/iam/users/${id}/force-logout`, { method: 'POST', body: '{}' }),
  listLoginLog: (params) => request(listPath('/api/v1/iam/login-log', params)),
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
  listSpendBudgets: () => request('/api/v1/spend-budgets'),
  createSpendBudget: (body) => request('/api/v1/spend-budgets', { method: 'POST', body: JSON.stringify(body) }),
  updateSpendBudget: (id, body) => request(`/api/v1/spend-budgets/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSpendBudget: (id) => request(`/api/v1/spend-budgets/${id}`, { method: 'DELETE' }),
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
  usageSummary: (qs) => request(`/api/v1/usage/summary${qs ? '?' + qs : ''}`),
  listMemberUsage: (qs) => request(`/api/v1/usage/members${qs ? '?' + qs : ''}`),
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
  effectivePrices: (qs) => request(`/api/v1/price-plans/effective${qs ? '?' + qs : ''}`),
  quotePrice: (body) => request('/api/v1/price-plans/quote', { method: 'POST', body: JSON.stringify(body) }),
  createPrice: (body) => request('/api/v1/price-plans', { method: 'POST', body: JSON.stringify(body) }),
  updatePrice: (id, body) => request(`/api/v1/price-plans/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  publishPrice: (id, body) => request(`/api/v1/price-plans/${id}/publish`, { method: 'POST', body: JSON.stringify(body || {}) }),
  retirePrice: (id) => request(`/api/v1/price-plans/${id}/retire`, { method: 'POST', body: '{}' }),
  restorePrice: (id) => request(`/api/v1/price-plans/${id}/restore`, { method: 'POST', body: '{}' }),
  deletePrice: (id) => request(`/api/v1/price-plans/${id}`, { method: 'DELETE' }),
  listFX: () => request('/api/v1/exchange-rates'),
  createFX: (body) => request('/api/v1/exchange-rates', { method: 'POST', body: JSON.stringify(body) }),
  listRecharges: (qs) => request(`/api/v1/recharges${qs ? '?' + qs : ''}`),
  createRecharge: (body) => request('/api/v1/recharges', { method: 'POST', body: JSON.stringify(body) }),
  confirmRecharge: (no) => request(`/api/v1/recharges/${encodeURIComponent(no)}/confirm`, { method: 'POST', body: '{}' }),
  listPayments: (qs) => request(`/api/v1/payments${qs ? '?' + qs : ''}`),
  getPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}`),
  syncPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/sync`, { method: 'POST', body: '{}' }),
  sandboxPay: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/sandbox-pay`, { method: 'POST', body: '{}' }),
  refundPayment: (no) => request(`/api/v1/payments/${encodeURIComponent(no)}/refund`, { method: 'POST', body: '{}' }),
  listOrders: (qs) => request(`/api/v1/orders${qs ? '?' + qs : ''}`),
  createOrder: (body) => request('/api/v1/orders', { method: 'POST', body: JSON.stringify(body) }),
  getOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}`),
  payOrder: (no, body) => request(`/api/v1/orders/${encodeURIComponent(no)}/pay`, { method: 'POST', body: JSON.stringify(body || {}) }),
  confirmOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}/confirm`, { method: 'POST', body: '{}' }),
  completeOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}/complete`, { method: 'POST', body: '{}' }),
  closeOrder: (no, body) => request(`/api/v1/orders/${encodeURIComponent(no)}/close`, { method: 'POST', body: JSON.stringify(body || {}) }),
  refundOrder: (no) => request(`/api/v1/orders/${encodeURIComponent(no)}/refund`, { method: 'POST', body: '{}' }),
  listBills: (qs) => request(`/api/v1/bills${qs ? '?' + qs : ''}`),
  billingGuide: (qs) => request(`/api/v1/billing-guide${qs ? '?' + qs : ''}`),
  listCredits: (qs) => request(`/api/v1/credits${qs ? '?' + qs : ''}`),
  grantCredit: (body) => request('/api/v1/credits', { method: 'POST', body: JSON.stringify(body) }),
  generateBill: (body) => request('/api/v1/bills', { method: 'POST', body: JSON.stringify(body) }),
  getBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}`),
  collectBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/collect`, { method: 'POST', body: '{}' }),
  settleBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/settle`, { method: 'POST', body: '{}' }),
  markBillPaid: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/pay`, { method: 'POST', body: '{}' }),
  reconcileBill: (no) => request(`/api/v1/bills/${encodeURIComponent(no)}/reconcile`, { method: 'POST', body: '{}' }),
  adjustBill: (no, body) => request(`/api/v1/bills/${encodeURIComponent(no)}/adjust`, { method: 'POST', body: JSON.stringify(body) }),
  listInvoices: (qs) => request(`/api/v1/invoices${qs ? '?' + qs : ''}`),
  requestInvoice: (body) => request('/api/v1/invoices', { method: 'POST', body: JSON.stringify(body) }),
  getInvoice: (no) => request(`/api/v1/invoices/${encodeURIComponent(no)}`),
  issueInvoice: (no) => request(`/api/v1/invoices/${encodeURIComponent(no)}/issue`, { method: 'POST', body: '{}' }),
  creditInvoice: (no) => request(`/api/v1/invoices/${encodeURIComponent(no)}/credit`, { method: 'POST', body: '{}' }),
  getInvoiceProfile: (qs) => request(`/api/v1/invoice-profile${qs ? '?' + qs : ''}`),
  updateInvoiceProfile: (body) => request('/api/v1/invoice-profile', { method: 'PUT', body: JSON.stringify(body) }),
  syncInvoiceProfile: (body) => request('/api/v1/invoice-profile/sync', { method: 'POST', body: JSON.stringify(body || {}) }),
  listReconTickets: (params) => request(listPath('/api/v1/recon-tickets', params)),
  getReconTicket: (no) => request(`/api/v1/recon-tickets/${encodeURIComponent(no)}`),
  closeReconTicket: (no, body) => request(`/api/v1/recon-tickets/${encodeURIComponent(no)}/close`, { method: 'POST', body: JSON.stringify(body || {}) }),
  listComputePools: (params) => request(listPath('/api/v1/compute/pools', params)),
  createComputePool: (body) => request('/api/v1/compute/pools', { method: 'POST', body: JSON.stringify(body) }),
  updateComputePool: (id, body) => request(`/api/v1/compute/pools/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listComputeInstances: (params) => request(listPath('/api/v1/compute/instances', params)),
  allocateCompute: (body) => request('/api/v1/compute/instances', { method: 'POST', body: JSON.stringify(body) }),
  releaseCompute: (id) => request(`/api/v1/compute/instances/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  sampleCompute: () => request('/api/v1/compute/sample', { method: 'POST', body: '{}' }),
  // inventory: raw reported rows, the sellable summary, and a manual report
  getInventory: () => request('/api/v1/compute/inventory'),
  getInventorySummary: () => request('/api/v1/compute/inventory/summary'),
  postInventory: (report) => request('/api/v1/compute/inventory', { method: 'POST', body: JSON.stringify(report) }),
  listKnowledgeBases: (qs) => request(`/api/v1/knowledge-bases${qs ? '?' + qs : ''}`),
  getAIEntry: () => request('/api/v1/ai-entry'),
  getKnowledgeBase: (id) => request(`/api/v1/knowledge-bases/${id}`),
  createKnowledgeBase: (body) => request('/api/v1/knowledge-bases', { method: 'POST', body: JSON.stringify(body) }),
  updateKnowledgeBase: (id, body) => request(`/api/v1/knowledge-bases/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteKnowledgePromptVersions: (id) => request(`/api/v1/knowledge-bases/${id}/prompt-versions`, { method: 'DELETE' }),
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
  deleteAgentPromptVersions: (id) => request(`/api/v1/agents/${id}/prompt-versions`, { method: 'DELETE' }),
  deleteAgent: (id) => request(`/api/v1/agents/${id}`, { method: 'DELETE' }),
  listSKUs: (qs) => request(`/api/v1/skus${qs ? '?' + qs : ''}`),
  createSKU: (body) => request('/api/v1/skus', { method: 'POST', body: JSON.stringify(body) }),
  updateSKU: (id, body) => request(`/api/v1/skus/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSKU: (id) => request(`/api/v1/skus/${id}`, { method: 'DELETE' }),
  previewPlan: (qs) => request(`/api/v1/catalog/preview${qs ? '?' + qs : ''}`),
  listBundleScenarios: (all) => request('/api/v1/bundle-scenarios' + (all ? '?all=1' : '')),
  createBundleScenario: (body) => request('/api/v1/bundle-scenarios', { method: 'POST', body: JSON.stringify(body) }),
  updateBundleScenario: (code, body) => request(`/api/v1/bundle-scenarios/${encodeURIComponent(code)}`, { method: 'PUT', body: JSON.stringify(body) }),
  catalogTargets: () => request('/api/v1/catalog/targets'),
  listBundles: () => request('/api/v1/bundles'),
  createBundle: (body) => request('/api/v1/bundles', { method: 'POST', body: JSON.stringify(body) }),
  updateBundle: (id, body) => request(`/api/v1/bundles/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  listSKUMappings: () => request('/api/v1/sku-mappings'),
  listProvisioning: (qs) => request(`/api/v1/provisioning${qs ? '?' + qs : ''}`),
  getProvisioning: (id) => request(`/api/v1/provisioning/${encodeURIComponent(id)}`),
  provisioningStats: () => request('/api/v1/provisioning/stats'),
  retryProvisioning: (id) => request(`/api/v1/provisioning/${encodeURIComponent(id)}/retry`, { method: 'POST', body: '{}' }),
  releaseProvisioning: (id) => request(`/api/v1/provisioning/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  listResources: (qs) => request(`/api/v1/resources${qs ? '?' + qs : ''}`),
  releaseResource: (id) => request(`/api/v1/resources/${encodeURIComponent(id)}/release`, { method: 'POST', body: '{}' }),
  getResource: (id) => request(`/api/v1/resources/${encodeURIComponent(id)}`),
  listResourceSamples: (id, qs) => request(`/api/v1/resources/${encodeURIComponent(id)}/samples${qs ? '?' + qs : ''}`),
  // Force release (platform only). kind is 'job' (a provisioning id) or 'instance' (an instance id).
  previewForceRelease: (kind, id) => request(forceReleasePath(kind, id)),
  forceRelease: (kind, id, body) => request(forceReleasePath(kind, id), { method: 'POST', body: JSON.stringify(body) }),
  health: () => request('/api/v1/health'),
  getTrace: (id) => request(`/api/v1/traces/${encodeURIComponent(id)}`),
  createQualityScore: (id, body) => request(`/api/v1/traces/${encodeURIComponent(id)}/scores`, { method: 'POST', body: JSON.stringify(body) }),
  listAlerts: () => request('/api/v1/alerts'),
  silenceAlert: (body) => request('/api/v1/alerts/silence', { method: 'POST', body: JSON.stringify(body) }),
  listAudit: (qs) => request(`/api/v1/audit${qs ? '?' + qs : ''}`),
  createExport: (body) => request('/api/v1/exports', { method: 'POST', body: JSON.stringify(body || {}) }),
  getExport: (id) => request(`/api/v1/exports/${id}`),
  downloadExport: (id) => saveExportFile(id),
  listNotifications: (qs) => request(`/api/v1/notifications${qs ? '?' + qs : ''}`),
  readNotification: (id) => request(`/api/v1/notifications/${id}/read`, { method: 'POST', body: '{}' }),
  readAllNotifications: () => request('/api/v1/notifications/read-all', { method: 'POST', body: '{}' }),
  listNotificationSubs: () => request('/api/v1/notification-subscriptions'),
  putNotificationSub: (body) => request('/api/v1/notification-subscriptions', { method: 'PUT', body: JSON.stringify(body) }),
  putFeishuDestination: (body) => request('/api/v1/notification-destinations/feishu', { method: 'PUT', body: JSON.stringify(body) }),
  listNotificationDeliveries: (qs) => request(`/api/v1/notification-deliveries${qs ? '?' + qs : ''}`),
  uploadStudioReference: async (file) => {
    const body = new FormData()
    body.append('file', file)
    const res = await fetch('/api/v1/studio/references', { method: 'POST', credentials: 'include', body })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      const err = new Error(typeof data.error === 'string' ? data.error : res.statusText)
      err.status = res.status
      err.code = typeof data.code === 'string' ? data.code : ''
      if (res.status === 401 || data.code === 'ACCOUNT_DISABLED' || data.code === 'MEMBER_PENDING') {
        window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: data.code || '' }))
      }
      throw err
    }
    return data
  },
  deleteStudioReference: (id) => request(`/api/v1/studio/references/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listStudioImages: (params) => {
    const q = new URLSearchParams()
    if (params && params.limit) q.set('limit', String(params.limit))
    if (params && params.before_created_at) q.set('before_created_at', params.before_created_at)
    if (params && params.before_id) q.set('before_id', params.before_id)
    const s = q.toString()
    return request('/api/v1/studio/images' + (s ? `?${s}` : ''))
  },
  studioReferenceURL: (id) => `/api/v1/studio/references/${encodeURIComponent(id)}`,
  studioImageFileURL: (id, index, download) => `/api/v1/studio/images/${encodeURIComponent(id)}/files/${index}${download ? '?download=1' : ''}`,
  listStudioConversations: (params) => {
    const q = new URLSearchParams()
    if (params?.studio) q.set('studio', params.studio)
    const s = q.toString()
    return request('/api/v1/studio/conversations' + (s ? `?${s}` : ''))
  },
  createStudioConversation: (body) => request('/api/v1/studio/conversations', { method: 'POST', body: JSON.stringify(body || {}) }),
  getStudioConversation: (id, params) => {
    const q = new URLSearchParams()
    if (params?.studio) q.set('studio', params.studio)
    const s = q.toString()
    return request(`/api/v1/studio/conversations/${encodeURIComponent(id)}` + (s ? `?${s}` : ''))
  },
  updateStudioConversation: (id, body) => request(`/api/v1/studio/conversations/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(body || {}) }),
  deleteStudioConversation: (id) => request(`/api/v1/studio/conversations/${encodeURIComponent(id)}`, { method: 'DELETE' }),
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
    if (res.status === 401 || data.code === 'ACCOUNT_DISABLED' || data.code === 'MEMBER_PENDING') {
      window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: data.code || '' }))
    }
    throw err
  }
  return data
}

export const gatewayURL = import.meta.env.VITE_GATEWAY_URL || 'http://127.0.0.1:8080'
