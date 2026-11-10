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

async function callGateway({ apiKey, path, method, body, signal }) {
  const res = await fetch(`${gatewayURL}${path}`, {
    method: method || 'POST',
    signal,
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${apiKey}`,
      'X-Request-Id': crypto.randomUUID(),
    },
    body: body == null ? undefined : JSON.stringify(body),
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

export function callChat({ apiKey, body, signal }) {
  return callGateway({ apiKey, path: '/v1/chat/completions', body, signal })
}

export function callImages({ apiKey, body, signal }) {
  return callGateway({ apiKey, path: '/v1/images/generations', body, signal })
}

export function runeCount(text) {
  return [...String(text ?? '')].length
}

export function imageRequestBody({ model, prompt, n, size, imageURLs, referenceIDs }) {
  const body = { model, prompt, n, size }
  if (imageURLs && imageURLs.length) body.image_urls = imageURLs
  if (referenceIDs && referenceIDs.length) body.reference_ids = referenceIDs
  return body
}

function downloadName(header, fallback) {
  const matched = /filename="([^"]+)"/.exec(header || '')
  return matched ? matched[1] : (fallback || 'image')
}

export async function downloadURL(url, filename) {
  const res = await fetch(url, { credentials: 'include' })
  if (!res.ok) throw new Error('download failed')
  const blob = await res.blob()
  const objectURL = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = objectURL
  link.download = downloadName(res.headers.get('Content-Disposition'), filename)
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(objectURL), 1500)
}

export async function downloadAllImages(items, gapMs = 400) {
  for (let i = 0; i < items.length; i += 1) {
    if (i > 0) await new Promise((resolve) => setTimeout(resolve, gapMs))
    await downloadURL(items[i].url, items[i].filename)
  }
}

export function callVideo({ apiKey, body }) {
  return callGateway({ apiKey, path: '/v1/videos', body })
}

export function getVideo({ apiKey, id }) {
  return callGateway({ apiKey, path: `/v1/videos/${encodeURIComponent(id)}`, method: 'GET' })
}

export function callSpeech({ apiKey, body }) {
  return callGateway({ apiKey, path: '/v1/audio/speech', body })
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
  if (code === 'PRICE_UNAVAILABLE') return '该模型还没有已发布的价格。图像按张、视频按秒、语音按万字符，需要对应单位的定价。'
  if (code === 'VIDEO_ADAPTER_UNAVAILABLE') return msg || '该渠道还没有视频生成适配器。'
  if (code === 'SPEECH_ADAPTER_UNAVAILABLE') return msg || '语音合成还没有厂商适配，本次不会转发到对话接口。'
  if (code === 'CONTENT_BLOCKED') return msg || '内容未通过审核。'
  if (code === 'VALIDATION_ERROR') return msg || '参数超出校验规则，请求未转发。'
  if (code === 'MODEL_NOT_AUTHORIZED') return '当前 Key 未被授权调用该模型。'
  if (code === 'MODEL_OFFLINE') return '该模型已下架。'
  if (code === 'INVALID_REQUEST') return msg || '请求格式不合法。'
  if (code === 'MODEL_NOT_FOUND') return '模型不存在或未对当前租户开放。'
  if (code === 'BAD_GATEWAY') return msg || '上游没有正常返回。'
  return code || msg || fallback || '请求失败'
}
