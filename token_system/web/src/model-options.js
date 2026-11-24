function aiBaseURL() {
  const fromEnv = import.meta.env.VITE_AI_BASE_URL
  if (fromEnv) return String(fromEnv).replace(/\/$/, '')
  return 'http://127.0.0.1:8085/v1'
}

export function isAIBaseURL(url) {
  const u = String(url || '').toLowerCase()
  const ai = aiBaseURL().toLowerCase().replace(/\/v1$/, '')
  return u.includes(ai) || u.includes(':8085')
}

export function groupMappedModels(routes, channels) {
  const chMap = new Map((channels || []).map((c) => [c.id, c]))
  const map = new Map()
  for (const row of routes || []) {
    const name = String(row.public_model || '').trim()
    if (!name) continue
    if (!map.has(name)) {
      map.set(name, { name, channels: [], pointsToAI: false, hasURL: false })
    }
    const g = map.get(name)
    const ch = chMap.get(row.channel_id)
    const label = row.channel_name || ch?.name || `#${row.channel_id}`
    if (!g.channels.includes(label)) g.channels.push(label)
    if (ch?.base_url) {
      g.hasURL = true
      if (isAIBaseURL(ch.base_url)) g.pointsToAI = true
    }
  }
  return [...map.values()].sort((a, b) => a.name.localeCompare(b.name))
}

export function mappingHint(name, models, kind) {
  const trimmed = String(name || '').trim()
  if (!trimmed) return ''
  const hit = (models || []).find((m) => m.name === trimmed)
  const ai = aiBaseURL()
  const verb = kind === 'agent' ? 'Agent 编排' : '知识库问答'
  if (!hit) {
    return `这个对外名还不在映射里。保存后请到映射页新增「${trimmed} → AI 渠道 ${ai}」。`
  }
  if (hit.pointsToAI) {
    return `已映射到 AI 渠道（${hit.channels.join('、')}）。试调用选 ${trimmed} 即可。`
  }
  if (!hit.hasURL) {
    return `已映射到 ${hit.channels.join('、')}。${verb} 需要这个对外名指向 ${ai}。`
  }
  return `当前指向 ${hit.channels.join('、')}，还不是 AI 渠道。${verb} 需要把该对外名指到 ${ai}。`
}
