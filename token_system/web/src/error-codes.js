// Error code -> user text and what to do next.
//
// The control plane answers { error, code, request_id }. `error` is a string;
// for 5xx it is already a generic Chinese sentence. A `message` of null means
// "keep the server's sentence" (it was written for people, or carries numbers).
const CODES = {
  // step-up and audit (batch 0A)
  REAUTH_REQUIRED: { message: null, hint: '输入当前登录密码后会自动继续刚才的操作。' },
  REAUTH_INVALID_PASSWORD: { message: '密码不正确', hint: '请重新输入当前登录账号的密码。' },
  REAUTH_SSO_ONLY: { message: null, hint: '单点登录账号没有本地密码，需由有本地账号的管理员操作。' },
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
  KIND_REQUIRED: { message: '请选择个人或企业', hint: '个人是散户主账号，企业是企业主账号。' },
  PHONE_REQUIRED: { message: '个人租户需要手机号', hint: '客户用这个手机号从门户登录。' },
  OWNER_CONTACT_REQUIRED: { message: '请填写手机号或邮箱', hint: '企业主账号至少要有一种登录方式。' },
  OWNER_EXISTS: { message: '这一户已经有主账号', hint: '刷新列表查看主账号，不要重复补开。' },
  LOGIN_TAKEN: { message: '这个登录名已经有人使用', hint: '换一个手机号或邮箱。' },
  EMAIL_TAKEN: { message: '这个邮箱已经注册', hint: '换一个邮箱，或让对方直接登录。' },
  PHONE_TAKEN: { message: '这个手机号已经注册', hint: '换一个手机号，或让对方直接登录。' },
  ENTERPRISE_EMAIL: { message: '这个邮箱属于已验证的企业域', hint: '个人租户不能用该邮箱。企业租户可以，或改用手机号。' },
  MIXED_IDENTITY: { message: '个人租户上已经有其他成员', hint: '个人租户只能有一个主账号。' },

  // catalog (catalog.MapError and httperr)
  BUNDLE_BINDING_VIOLATION: { message: null, hint: '套餐里的资源绑定关系不满足，请先调整组合。' },
  INSUFFICIENT_RESOURCE_INVENTORY: { message: '资源库存不足', hint: '到“库存”确认可售量，或换一个集群、规格。' },
  INVENTORY_UNREPORTED: { message: null, hint: '这类资源还没有集群上报。到“库存”确认采集是否接入，这不是售罄。' },
  INVENTORY_STALE: { message: null, hint: '上报已过期，数据恢复后才能下单。到“库存”查看最后上报时间，这不是售罄。' },
  NO_JOINT_CLUSTER: { message: null, hint: '订单里的资源没有一个集群能同时提供。按提示补齐缺的那类资源，或到“库存”查看各集群的上报。' },
  ANCHOR_CLUSTER_SHORT: { message: null, hint: '这笔追加只能买原实例所在位置还有的数量，不能改到别处。' },
  SKU_OFF_SHELF: { message: '商品已下架', hint: '重新上架后再试。' },
  DELIVERY_NOT_READY: { message: '商品还不能交付', hint: '先到商品里补齐交付配置并标记可交付。' },
  SKU_PRICE_MISSING: { message: null, hint: '包月商品要先有生效中的价格才能上架。到商品卡片的「定价」发布价格后再上架。' },
  ALREADY_RELEASED: { message: '资源已经释放过了', hint: '刷新列表查看最新状态。' },
  SKU_IN_USE: { message: '商品仍被订单或资源引用', hint: '先释放关联的资源，再删除商品。' },

  // force release (batch 2B)
  FORCE_RELEASE_NOT_ALLOWED: { message: null, hint: '只有失败、已回滚或部分回滚的开通任务可以强制释放；已开通的资源属于租户，请由租户自己释放。' },
  FORCE_RELEASE_IN_PROGRESS: { message: null, hint: '任务正在处理中，等它结束后刷新再试。' },
  FORCE_RELEASE_PROVIDER_FAILED: { message: null, hint: '底层资源没有释放成功，任务和资源保持原样。修复后可以再次强制释放。' },
  JOB_FORCE_RELEASED: { message: null, hint: '这个任务已被平台强制释放，不能再重试；需要的话请租户重新下单。' },
  CONFIRM_MISMATCH: { message: null, hint: '输入的编号要和对象编号完全一致。' },

  // not configured (batch 0A)
  STUDIO_UNAVAILABLE: { message: null, hint: '试炼场服务未就绪。' },
  OBJECT_STORE_NOT_CONFIGURED: { message: null, hint: '部署里还没有配置对象存储。' },
  CATALOG_NOT_CONFIGURED: { message: null, hint: '部署里还没有启用商品目录。' },
  PORTAL_UNAVAILABLE: { message: null, hint: '客户门户暂不可用。' },
  PASSWORD_CHANGE_UNAVAILABLE: { message: null, hint: '当前登录方式不支持在这里改密码。' },
  SMS_UNAVAILABLE: { message: null, hint: '短信服务未配置。' },
  SMS_FAILED: { message: null, hint: '短信发送失败，请稍后重试。' },
  FACE_PROVIDER_NOT_CONFIGURED: { message: null, hint: '人脸核验服务未配置。' },
  FACE_NOT_PASSED: { message: null, hint: '支付宝还没有返回通过。请法人完成扫码人脸后再试。' },
  FACE_NOT_STARTED: { message: null, hint: '请先发起人脸核验。' },
  FACE_IDENTITY_MISSING: { message: null, hint: '这次申请没有身份证号。驳回后重新提交，并填写法定代表人身份证号。' },
  LEGAL_ID_MISMATCH: { message: null, hint: '身份证号要和申请时填写的一致。' },
  PAYMENT_NOT_DISPATCHED: { message: null, hint: '平台还没有向对公账户打款。到账后再回填金额。' },
  INVOICE_KIND: { message: null, hint: '发票类型只能是专票或普票。' },
  INVOICE_SPECIAL_PROFILE: { message: null, hint: '专票需要地址、电话、开户行和银行账号。' },
  COMPUTE_NOT_CONFIGURED: { message: null, hint: '部署里还没有接入算力服务。' },
  INVENTORY_NOT_CONFIGURED: { message: null, hint: '部署里还没有接入库存服务。' },
  KAFKA_UNAVAILABLE: { message: null, hint: '消息队列不可用。' },
  BILLING_NOT_CONFIGURED: { message: null, hint: '计费服务未配置。' },
  NOTIFICATIONS_UNAVAILABLE: { message: null, hint: '通知服务暂不可用。' },
  AI_NOT_CONFIGURED: { message: null, hint: 'AI 平台未配置。' },
  SIGNER_NOT_CONFIGURED: { message: null, hint: '签名服务未配置。' },

  // alert silence (batch 6B)
  ALERT_SILENCE_INVALID: { message: null, hint: '静默时长是 0 到 168 的整数小时，0 表示取消静默。' },
  ALERT_STATE_UNAVAILABLE: { message: null, hint: '告警状态暂时写不进去，请稍后重试。' },

  // full-list CSV (batch 6C). The server's own sentence stays in `error`.
  EXPORT_KIND_UNKNOWN: { message: null, hint: '这种列表不能导出。' },
  EXPORT_NOT_READY: { message: null, hint: '文件还在生成，请稍后再下载。' },
  EXPORT_TOO_LARGE: { message: null, hint: '匹配行数超过 10 万，请缩小筛选后再导出。' },
  EXPORT_FAILED: { message: null, hint: '导出没有完成，请重试。' },
  INVALID_FILTER: { message: null, hint: '筛选条件不正确。' },

  // console provisioning stream (batch 6D). A closed stream is not an error
  // the page shows; the list goes back to its 8s poll.
  SSE_DISABLED: { message: null, hint: '开通状态推送已关闭，页面会继续定时刷新。' },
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
