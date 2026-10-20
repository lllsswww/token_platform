import { gatewayURL } from './api'

export async function loadGatewayModels(apiKey) {
  const res = await fetch(`${gatewayURL}/v1/models`, {
    headers: { Authorization: `Bearer ${apiKey}` },
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const err = new Error(data?.error?.message || data?.error?.code || res.statusText)
    err.code = data?.error?.code
    throw err
  }
  return (data.data || []).map((m) => m.id).filter(Boolean)
}

export async function callChat({ apiKey, body }) {
  const res = await fetch(`${gatewayURL}/v1/chat/completions`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${apiKey}`,
      'X-Request-Id': crypto.randomUUID(),
    },
    body: JSON.stringify(body),
  })
  const raw = await res.text()
  let data = null
  try { data = raw ? JSON.parse(raw) : null } catch { data = null }
  return {
    ok: res.ok,
    status: res.status,
    data,
    raw,
    requestId: res.headers.get('X-Request-Id') || '',
  }
}

export function assistantText(data) {
  const content = data?.choices?.[0]?.message?.content
  if (typeof content === 'string') return content
  if (Array.isArray(content)) return content.map((part) => part?.text || part?.content || '').join('')
  return data?.choices?.[0]?.text || ''
}

export function explainGatewayError(data, fallback) {
  const code = data?.error?.code
  const msg = data?.error?.message
  if (code === 'INSUFFICIENT_BALANCE') return '余额不足，请求未转发。请先到余额充值入账。'
  if (code === 'CREDIT_LIMIT_EXCEEDED') return '后付费信用额度不足，请求未转发。'
  if (code === 'TENANT_INACTIVE') return '租户已停用，请求未转发。'
  if (code === 'PRICE_UNAVAILABLE') return '该模型还没有已发布的价格。'
  if (code === 'VALIDATION_ERROR') return msg || '参数超出校验规则，请求未转发。'
  if (code === 'MODEL_NOT_AUTHORIZED') return '当前 Key 未被授权调用该模型。'
  if (code === 'MODEL_OFFLINE') return '该模型已下架。'
  if (code === 'INVALID_REQUEST') return msg || '请求格式不合法。'
  if (code === 'MODEL_NOT_FOUND') return '模型不存在或未对当前租户开放。'
  return code || msg || fallback || '请求失败'
}
