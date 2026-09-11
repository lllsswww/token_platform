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
    blurb: '上游地址、探活路径与密钥全部来自配置。绿点表示探活通过，红点表示不健康或熔断。',
    caps: ['channel.read'],
    menu: true,
  },
  {
    path: '/routes',
    name: '映射',
    blurb: '一个对外模型可以勾选多条渠道，按权重分流。查找路径始终是 model → mapping → channel。',
    caps: ['route.read'],
    menu: true,
  },
  {
    path: '/routing',
    name: '路由观察',
    blurb: '最近一次探活与熔断中的渠道。不是全量日志。',
    caps: ['channel.health.read'],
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
    blurb: '必须携带平台签发的完整 Key，走与真实客户端相同的网关路径。成功后可对照用量列表。',
    caps: ['playground.execute'],
    menu: true,
  },
  {
    path: '/usage',
    name: '用量',
    blurb: '请求级明细。由计量服务写入，不是网关直写库。没有金额。',
    caps: ['usage.read'],
    menu: true,
  },
  {
    path: '/metering',
    name: '计量流水',
    blurb: '按小时聚合的用量，可下钻到 request_id。给报表用，不是扣款指令。',
    caps: ['metering.read'],
    menu: true,
  },
  {
    path: '/pipeline',
    name: '管道',
    blurb: 'Kafka 积压、最近一次消费、死信。三个数字看健康，不要当成 Kafka 控制台。',
    caps: ['metering.read'],
    menu: true,
  },
  {
    path: '/rate-limits',
    name: '限流',
    blurb: '全局 / 租户 / Key 的 RPM、TPM 与并发。超限返回 429，不打上游。',
    caps: ['ratelimit.read'],
    menu: true,
  },
  {
    path: '/quotas',
    name: '配额',
    blurb: '自然月请求次数上限。配额是用量，不是余额。',
    caps: ['quota.read'],
    menu: true,
  },
  {
    path: '/counters',
    name: '计数',
    blurb: '只读当前窗口与本月已用。不要把这里当成账单。',
    caps: ['ratelimit.read', 'quota.read'],
    menu: true,
  },
  {
    path: '/users',
    name: '用户',
    blurb: '创建登录账号、绑定平台角色与租户。能力来自角色映射，不按用户名写死。',
    caps: ['iam.read'],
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
