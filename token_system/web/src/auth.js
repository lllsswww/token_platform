import { reactive } from 'vue'

export const session = reactive({
  loaded: false,
  user: null,
  roles: [],
  capabilities: [],
  data_scope: null,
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
}

export function clearSession() {
  session.user = null
  session.roles = []
  session.capabilities = []
  session.data_scope = null
}

export function scopeLabel() {
  const ds = session.data_scope
  if (!ds) return ''
  if (ds.type === 'tenant') return `租户 #${ds.tenant_id}`
  return '平台'
}
