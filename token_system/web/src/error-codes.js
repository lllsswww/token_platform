// Error code -> user text and what to do next.
//
// The control plane answers { error, code, request_id }. `error` is a string;
// for 5xx it is already a generic Chinese sentence. A `message` of null means
// "keep the server's sentence" (it was written for people, or carries numbers).
const CODES = {
  // step-up and audit (batch 0A)
  REAUTH_REQUIRED: { message: null, hint: '输入当前登录密码后会自动继续刚才的操作。' },
  REAUTH_INVALID_PASSWORD: { message: '密码不正确', hint: '请重新输入当前登录账号的密码。' },
  REAUTH_UNAVAILABLE: { message: null, hint: '当前部署没有启用二次验证，请联系平台管理员。' },
  REASON_REQUIRED: { message: null, hint: '这类操作会写入审计，请填写操作原因。' },
  LOGIN_LOCKED: { message: '密码错误次数过多', hint: '请 15 分钟后再试。' },

  // request layer (batch P1): produced in the browser, never by the server
  REQUEST_TIMEOUT: { message: null, hint: '服务响应太慢；稍后刷新，仍然失败时联系管理员。' },
  REQUEST_ABORTED: { message: '请求已取消', hint: '' },
  NETWORK_ERROR: { message: null, hint: '确认网络和后端服务可用后重试。' },

  // generic
  INTERNAL_ERROR: { message: null, hint: '服务暂时出错，请稍后重试；仍然失败时把请求编号发给管理员。' },
  SERVICE_UNAVAILABLE: { message: null, hint: '依赖的服务暂时不可用，请稍后重试。' },
  INVALID_REQUEST: { message: null, hint: '请检查填写的内容后重试。' },
  NOT_FOUND: { message: '对象不存在或已被删除', hint: '刷新列表后确认。' },
  PASSWORD_CHANGE_REQUIRED: { message: '需要先修改初始密码', hint: '修改密码后再继续。' },

  // catalog (catalog.MapError and httperr)
  BUNDLE_BINDING_VIOLATION: { message: null, hint: '套餐里的资源绑定关系不满足，请先调整组合。' },
  INSUFFICIENT_RESOURCE_INVENTORY: { message: '资源库存不足', hint: '到“库存”确认可售量，或换一个集群、规格。' },
  SKU_OFF_SHELF: { message: '商品已下架', hint: '重新上架后再试。' },
  DELIVERY_NOT_READY: { message: '商品还不能交付', hint: '先到商品里补齐交付配置并标记可交付。' },
  SKU_PRICE_MISSING: { message: null, hint: '包月商品要先有生效中的价格才能上架。到商品卡片的「定价」发布价格后再上架。' },
  ALREADY_RELEASED: { message: '资源已经释放过了', hint: '刷新列表查看最新状态。' },
  SKU_IN_USE: { message: '商品仍被订单或资源引用', hint: '先释放关联的资源，再删除商品。' },

  // not configured (batch 0A)
  STUDIO_UNAVAILABLE: { message: null, hint: '试炼场服务未就绪。' },
  OBJECT_STORE_NOT_CONFIGURED: { message: null, hint: '部署里还没有配置对象存储。' },
  CATALOG_NOT_CONFIGURED: { message: null, hint: '部署里还没有启用商品目录。' },
  PORTAL_UNAVAILABLE: { message: null, hint: '客户门户暂不可用。' },
  PASSWORD_CHANGE_UNAVAILABLE: { message: null, hint: '当前登录方式不支持在这里改密码。' },
  SMS_UNAVAILABLE: { message: null, hint: '短信服务未配置。' },
  SMS_FAILED: { message: null, hint: '短信发送失败，请稍后重试。' },
  FACE_PROVIDER_NOT_CONFIGURED: { message: null, hint: '人脸核验服务未配置。' },
  COMPUTE_NOT_CONFIGURED: { message: null, hint: '部署里还没有接入算力服务。' },
  INVENTORY_NOT_CONFIGURED: { message: null, hint: '部署里还没有接入库存服务。' },
  KAFKA_UNAVAILABLE: { message: null, hint: '消息队列不可用。' },
  BILLING_NOT_CONFIGURED: { message: null, hint: '计费服务未配置。' },
  NOTIFICATIONS_UNAVAILABLE: { message: null, hint: '通知服务暂不可用。' },
  AI_NOT_CONFIGURED: { message: null, hint: 'AI 平台未配置。' },
  SIGNER_NOT_CONFIGURED: { message: null, hint: '签名服务未配置。' },
}

export function errorCodeInfo(code) {
  return code && Object.prototype.hasOwnProperty.call(CODES, code) ? CODES[code] : null
}

// describeError turns anything thrown by api.js into what the UI should show.
export function describeError(err, fallback = '操作失败') {
  const code = typeof err?.code === 'string' ? err.code : ''
  const info = errorCodeInfo(code)
  const raw = typeof err?.message === 'string' ? err.message.trim() : ''
  return {
    code,
    message: (info && info.message) || raw || fallback,
    hint: info?.hint || '',
    requestId: typeof err?.request_id === 'string' ? err.request_id : '',
    cancelled: err?.cancelled === true,
  }
}

export const knownErrorCodes = () => Object.keys(CODES)
