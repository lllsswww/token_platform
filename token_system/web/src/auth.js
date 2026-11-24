import { reactive } from 'vue'

export const session = reactive({
  loaded: false,
  user: null,
  roles: [],
  capabilities: [],
  data_scope: null,
  requireVerifiedEmail: false,
  mustChangePassword: false,
})

export function hasCap(code) {
  return session.capabilities.includes(code)
}

export function hasAny(codes) {
  if (!codes || codes.length === 0) return true
  return codes.some((c) => session.capabilities.includes(c))
}

export function applyIdentity(data) {
  session.user = data?.user || null
  session.roles = data?.roles || []
  session.capabilities = data?.capabilities || []
  session.data_scope = data?.data_scope || null
  session.requireVerifiedEmail = data?.require_verified_email === true
  session.mustChangePassword = data?.must_change_password === true
}

export function clearSession() {
  session.user = null
  session.roles = []
  session.capabilities = []
  session.data_scope = null
  session.requireVerifiedEmail = false
  session.mustChangePassword = false
}

export function accountName() {
  const user = session.user || {}
  const ds = session.data_scope
  const roles = session.roles || []
  const main = roles.includes('individual') || roles.includes('tenant_admin')
  if (ds?.type === 'tenant' && main && ds.tenant_name) return ds.tenant_name
  return user.display_name || user.name || '用户'
}

export function scopeLabel() {
  const ds = session.data_scope
  if (!ds) return ''
  if (ds.type === 'tenant') {
    const name = ds.tenant_name || ''
    const roles = session.roles || []
    if (roles.includes('tenant_user')) return name ? `所属账号 ${name}` : '所属企业账号'
    if (ds.tenant_kind === 'personal') return name ? `个人账号 ${name}` : '个人账号'
    return name ? `企业账号 ${name}` : '企业账号'
  }
  return '平台'
}

const LOGIN_SURFACE = 'login-surface'

export function setLoginSurface(surface) {
  try {
    sessionStorage.setItem(LOGIN_SURFACE, surface === 'portal' ? 'portal' : 'console')
  } catch {
    /* ignore */
  }
}

export function loginPath() {
  try {
    if (sessionStorage.getItem(LOGIN_SURFACE) === 'portal') return '/portal/login'
  } catch {
    /* ignore */
  }
  return '/login'
}

export function isTenantScope() {
  return session.data_scope?.type === 'tenant'
}

const LAND_COOKIE = 'cp_land'

export function takeLandCookie() {
  try {
    const has = document.cookie.split(';').some((part) => part.trim().startsWith(`${LAND_COOKIE}=`))
    if (has) document.cookie = `${LAND_COOKIE}=; Max-Age=0; path=/`
    return has
  } catch {
    return false
  }
}

export function entryMatchesSession(entry) {
  const tenant = isTenantScope()
  if (entry === 'portal') return tenant
  if (entry === 'console') return !tenant && !!session.user
  return false
}
