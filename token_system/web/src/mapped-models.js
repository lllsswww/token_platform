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

export async function loadMappedPrices() {
  if (!hasCap('price.read') && !hasCap('sku.read')) return []
  const data = await api.effectivePrices()
  return data.items || []
}
