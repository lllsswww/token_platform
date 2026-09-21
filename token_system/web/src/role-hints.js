/** Preset role copy. Codes stay stable; this only explains who the role is for. */
export const roleHints = {
  platform_admin: {
    audience: '平台运营',
    scope: '全平台',
    summary: '能改渠道、价格、用户和全部写操作。不要绑到某个租户。',
  },
  ops_readonly: {
    audience: '值班巡检',
    scope: '全平台只读',
    summary: '能看配置、用量、账单，并试调用。不能改价、签发 API Key、确认充值。',
  },
  tenant_admin: {
    audience: '客户管理员',
    scope: '本租户',
    summary: '能给本租户签发、冻结、轮换 API Key、下单、管知识库。不能改全局渠道、价格或 IAM。',
  },
  tenant_user: {
    audience: '客户开发者',
    scope: '本租户',
    summary: '能试调用、看用量和下单。不能签发 API Key，也不能改限流配额。',
  },
}

export function hintFor(code) {
  return roleHints[code] || {
    audience: '自定义',
    scope: '由能力映射决定',
    summary: '能力码在「能力映射」里勾选，菜单只认勾上的码。',
  }
}

export function isTenantPreset(code) {
  return code === 'tenant_admin' || code === 'tenant_user'
}

export function isPlatformPreset(code) {
  return code === 'platform_admin' || code === 'ops_readonly'
}

export function roleLabel(role) {
  if (!role) return ''
  return role.name || role.code || ''
}
