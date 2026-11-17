/** Preset role copy. Codes stay stable; this only explains who the role is for. */
export const roleHints = {
  platform_admin: {
    audience: '平台管理员',
    scope: '全平台',
    summary: '控制台全部权限，包含运营与运维。不能代客充值、下单或签发 API Key。不要绑到某个租户。',
  },
  operator: {
    audience: '运营',
    scope: '全平台',
    summary: '在商品管理里上架单品和套餐、发放赠送、调整配额，并只读核对账户、流水、订单和账单。不能退款、出账、改 IAM、停用租户或改渠道密钥。',
  },
  ops: {
    audience: '运维',
    scope: '全平台',
    summary: '改映射权重、重放死信、冻结和吊销 Key、拉黑、重试开通、分配和释放实例。不能发布价格、退款、发放额度或释放客户已开通资源。',
  },
  ops_readonly: {
    audience: '值班巡检',
    scope: '全平台只读',
    summary: '能看配置、用量、账单。不能改价、签发 API Key、确认充值，也不能代客试调用。确认值班身份后再改绑到运维，不要把写权限补进这个角色。',
  },
  tenant_admin: {
    audience: '主账号',
    scope: '本租户',
    summary: '企业认证通过后授予。可创建子账号，并管理本主账号下的 API Key、充值、订单、知识库和已开通资源。子账号的数据、权限和账单都归本主账号。认证通过前不能后付、提额、对公或开放邮箱域。',
  },
  tenant_user: {
    audience: '子账号',
    scope: '所属主账号',
    summary: '在主账号授权范围内使用分配给自己的 Key，试调用，看自己的用量和站内信。用量和账单记在主账号上。不能充值、下单、改知识库、释放资源或创建其他子账号。',
  },
  individual: {
    audience: '散户',
    scope: '个人租户',
    summary: '手机号注册得到的普通账号。管理自己的 Key、充值、订单、知识库和已开通资源。可以查看站内信，并为本租户开关邮件和飞书。企业管理员需另行提交企业资料，审核通过后才会授予。不能创建子账号，不能后付或登记企业邮箱域。提额前需完成个人实名。',
  },
}

export function accountKindLabel(kind, role) {
  const resolved = kind || (role === 'tenant_admin' || role === 'individual' ? 'main' : role === 'tenant_user' ? 'sub' : '')
  if (resolved === 'main') return '主账号'
  if (resolved === 'sub') return '子账号'
  return role || '—'
}

export function hintFor(code) {
  return roleHints[code] || {
    audience: '自定义',
    scope: '由能力映射决定',
    summary: '能力码在「能力映射」里勾选，菜单只认勾上的码。',
  }
}

export function isTenantPreset(code) {
  return code === 'tenant_admin' || code === 'tenant_user' || code === 'individual'
}

export function isPlatformPreset(code) {
  return code === 'platform_admin' || code === 'operator' || code === 'ops' || code === 'ops_readonly'
}

const portalRoleNames = {
  tenant_admin: '企业管理员',
  tenant_user: '成员',
  individual: '个人账号',
  platform_admin: '平台管理员',
  operator: '运营',
  ops: '运维',
  ops_readonly: '值班巡检',
}

export function portalRoleLabel(code) {
  if (!code) return ''
  return portalRoleNames[code] || hintFor(code).audience || code
}

const portalRoleOrder = ['tenant_admin', 'individual', 'tenant_user', 'platform_admin', 'operator', 'ops', 'ops_readonly']

export function sessionRoleLabel(roles) {
  const list = roles || []
  for (const code of portalRoleOrder) {
    if (list.includes(code)) return portalRoleLabel(code)
  }
  return list.length ? portalRoleLabel(list[0]) : ''
}

export function roleLabel(role) {
  if (!role) return ''
  return role.name || role.code || ''
}
