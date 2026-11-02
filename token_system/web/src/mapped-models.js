import { api } from './api'
import { hasCap } from './auth'

// Enabled mappings are the shared model list.
// Admins read model_route directly. Portal users read the same rows through catalog targets.
export async function loadMappedModels() {
  const names = new Set()
  if (hasCap('route.read')) {
    const data = await api.listRoutes()
    for (const row of data.items || []) {
      const name = String(row.public_model || '').trim()
      if (!name || row.status !== 'enabled' || row.channel_status !== 'enabled') continue
      names.add(name)
    }
    return [...names].sort((a, b) => a.localeCompare(b))
  }
  if (hasCap('sku.read')) {
    const data = await api.catalogTargets()
    for (const id of data.models || []) {
      const name = String(id || '').trim()
      if (name) names.add(name)
    }
  }
  return [...names].sort((a, b) => a.localeCompare(b))
}

function modalityRank(modality) {
  return { image: 50, video: 40, speech: 30, embedding: 20, completion: 10, chat: 0 }[modality] || 0
}

export async function loadMappedModelMeta() {
  const map = new Map()
  if (hasCap('route.read')) {
    const data = await api.listRoutes()
    for (const row of data.items || []) {
      const name = String(row.public_model || '').trim()
      if (!name || row.status !== 'enabled' || row.channel_status !== 'enabled') continue
      const modality = row.modality || 'chat'
      const prev = map.get(name)
      if (!prev || modalityRank(modality) > modalityRank(prev.modality)) map.set(name, { id: name, modality })
    }
  } else if (hasCap('sku.read')) {
    const data = await api.catalogTargets()
    const mods = new Map((data.model_modalities || []).map((row) => [String(row.id || '').trim(), row.modality || 'chat']))
    for (const id of data.models || []) {
      const name = String(id || '').trim()
      if (!name) continue
      map.set(name, { id: name, modality: mods.get(name) || 'chat' })
    }
  }
  return [...map.values()].sort((a, b) => a.id.localeCompare(b.id))
}

export async function loadMappedPrices() {
  if (!hasCap('price.read') && !hasCap('sku.read')) return []
  const data = await api.effectivePrices()
  return data.items || []
}
