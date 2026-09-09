export const registry = [
  {
    path: '/home',
    name: '工作台',
    blurb: '',
    caps: [],
    menu: false,
  },
  {
    path: '/channels',
    name: '渠道',
    blurb: '上游地址与密钥全部来自配置，网关代码里没有写死的模型 URL。',
    caps: ['channel.read'],
    menu: true,
  },
  {
    path: '/routes',
    name: '映射',
    blurb: '对外模型名绑定到某条渠道；查找路径始终是 model → mapping → channel。',
    caps: ['route.read'],
    menu: true,
  },
  {
    path: '/tenants',
    name: '租户',
    blurb: '一个租户可以有多把 Key。停用后其下 Token 全部不可用。',
    caps: ['tenant.read'],
    menu: true,
  },
  {
    path: '/tokens',
    name: 'Token',
    blurb: '签发平台 Key。明文只出现一次；列表只显示前缀。吊销后新请求立即失败。',
    caps: ['token.read'],
    menu: true,
  },
  {
    path: '/playground',
    name: '试调用',
    blurb: '必须携带平台签发的完整 Key，走与真实客户端相同的网关路径。',
    caps: ['playground.execute'],
    menu: true,
  },
  {
    path: '/users',
    name: '用户',
    blurb: '创建登录账号、绑定平台角色与租户。能力来自角色映射，不按用户名写死。',
    caps: ['iam.read'],
    menu: true,
  },
  {
    path: '/roles',
    name: '角色',
    blurb: '角色只是算出能力码的配置。仍有用户绑定时不能删除。',
    caps: ['iam.read'],
    menu: true,
  },
  {
    path: '/capabilities',
    name: '能力映射',
    blurb: '给角色勾选能力码。码来自目录，不能在前端手填新码。',
    caps: ['iam.write'],
    menu: true,
  },
]

export function pageByPath(path) {
  return registry.find((p) => p.path === path) || null
}

export function firstAllowedPath(hasAny) {
  const hit = registry.find((p) => p.menu && hasAny(p.caps))
  return hit ? hit.path : '/home'
}
