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
    summary: '上架、编排套餐、发布价格、发放赠送、调整配额，并只读核对账户、流水、订单和账单。不能退款、出账、改 IAM、停用租户或改渠道密钥。',
  },
  ops: {
    audience: '运维',
    scope: '全平台',
    summary: '改映射权重、重放死信、冻结和吊销 Key、拉黑、重试开通、分配和释放实例。不能发布价格、退款、发放额度或释放客户已开通资源。',
  },
  ops_readonly: {
    audience: '值班巡检',
    scope: '全平台只读',
    summary: '能看配置、用量、账单，并试调用。不能改价、签发 API Key、确认充值。确认值班身份后再改绑到运维，不要把写权限补进这个角色。',
  },
  tenant_admin: {
    audience: '企业管理员',
    scope: '本企业租户',
    summary: '管理本企业成员、API Key、充值、订单、知识库和已开通资源。可以查看站内信，并为本租户开关邮件和飞书。认证通过前不能后付、提额、对公或开放邮箱域。',
  },
  tenant_user: {
    audience: '企业员工',
    scope: '本企业租户',
    summary: '使用分配给自己的 Key，试调用，看自己的用量、在售商品和站内信。不能充值、下单、改知识库、释放企业资源或改通知订阅。',
  },
  individual: {
    audience: '散户',
    scope: '个人租户',
    summary: '管理自己的 Key、充值、订单、知识库和已开通资源。可以查看站内信，并为本租户开关邮件和飞书。没有成员页，不能后付或登记企业邮箱域。提额前需完成个人实名。',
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
  return code === 'tenant_admin' || code === 'tenant_user' || code === 'individual'
}

export function isPlatformPreset(code) {
  return code === 'platform_admin' || code === 'operator' || code === 'ops' || code === 'ops_readonly'
}

export function roleLabel(role) {
  if (!role) return ''
  return role.name || role.code || ''
}
