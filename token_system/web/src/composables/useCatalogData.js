import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import { STOCK_STATE_LABELS, isReportStock, specOf, stockState } from '../catalog-util'

// Data and sellability rules shared by the console shelf (ConsoleCatalog) and
// the customer shop (PortalShop): what is loaded, and whether one SKU or one
// bundle can be ordered right now.
//
// The result is a reactive object, so a component can take it as one prop and
// read `data.items` without `.value`.
export function useCatalogData(surface) {
  const items = ref([])
  const bundles = ref([])
  const scenarios = ref([])
  const tenants = ref([])
  const targets = ref({ models: [], pools: [], inventory_source: 'legacy', storage: [], network: [] })
  const targetsLoaded = ref(false)
  const error = ref('')
  const notice = ref('')
  const loading = ref(true)
  const scenarioFilter = ref('all')

  const canPickTenant = computed(() => hasCap('tenant.read') && surface.pickTenant)
  const activeScenarios = computed(() => scenarios.value.filter((sc) => sc.status !== 'disabled'))
  const activeScenarioCodes = computed(() => new Set(activeScenarios.value.map((sc) => sc.code)))

  function setScenarioFilter(code) {
    scenarioFilter.value = code
  }

  function skuByCode(code) {
    return items.value.find((item) => item.sku_code === code)
  }

  async function reload() {
    error.value = ''
    try {
      const [skuData, bundleData, scenarioData] = await Promise.all([
        api.listSKUs(),
        api.listBundles(),
        api.listBundleScenarios(hasCap('bundle.write')),
      ])
      items.value = (skuData.items || []).filter((x) => x.resource_type !== 'token')
      bundles.value = bundleData.items || []
      scenarios.value = scenarioData.items || []
      if (scenarioFilter.value !== 'all' && scenarioFilter.value !== 'other' && !activeScenarioCodes.value.has(scenarioFilter.value)) {
        scenarioFilter.value = 'all'
      }
    } catch (e) {
      error.value = e.message
    } finally {
      loading.value = false
    }
  }

  async function loadTargets() {
    try {
      const data = await api.catalogTargets()
      targets.value = {
        models: data.models || [],
        pools: data.pools || [],
        inventory_source: data.inventory_source || 'legacy',
        storage: data.storage || [],
        network: data.network || [],
      }
      targetsLoaded.value = true
    } catch (e) {
      targets.value = { models: [], pools: [], inventory_source: 'legacy', storage: [], network: [] }
      targetsLoaded.value = false
      if (!error.value) error.value = e.message
    }
  }

  async function init() {
    // The tenant box searches on its own. Do not download every tenant up front.
    await Promise.all([reload(), loadTargets()])
  }

  // The tenant an order is created for: the one picked in the dialog, else the
  // session's own tenant. The box no longer preloads every tenant, so the old
  // "first tenant the operator can see" fallback does not fire.
  function orderTenantId(picked) {
    if (picked) return Number(picked)
    return session.data_scope?.tenant_id || Number(tenants.value[0]?.id || 0)
  }

  function listedModel(name) {
    if (!name || !targetsLoaded.value) return true
    return (targets.value.models || []).includes(name)
  }

  function listedPool(id) {
    if (!id || !targetsLoaded.value) return true
    return (targets.value.pools || []).some((p) => String(p.id) === String(id))
  }

  // Report mode: storage / network stock is the live sellable count from the
  // collector reports; the old `stock` counter is not used (and not required).
  function reportShelf(item) {
    return isReportStock(item) || targets.value.inventory_source === 'report'
  }

  function stockText(item, s) {
    if (reportShelf(item) && item.inventory) return stockState(item).text || '库存未上报'
    if (reportShelf(item)) return '库存未上报'
    return `还可卖 ${s.stock ?? '—'}`
  }

  function bindingLabel(item) {
    const s = specOf(item)
    if (item.resource_type === 'token') {
      const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
      if (!model) return '还没关联模型'
      return listedModel(model) ? `模型 ${model}` : `模型 ${model}（路由未启用）`
    }
    if (item.resource_type === 'compute') {
      if (!s.pool_id) return '还没关联算力资源池'
      const model = s.model || s.public_model || ''
      const poolText = listedPool(s.pool_id) ? `资源池 #${s.pool_id}` : `资源池 #${s.pool_id}（未启用）`
      const cards = `${s.gpu_type || '资源池'} × ${s.gpu_count || 1}`
      const modelText = !model ? '' : listedModel(model) ? ` · 模型 ${model}` : ` · 模型 ${model}（路由未启用）`
      return `${poolText} · ${cards}${modelText}`
    }
    if (item.resource_type === 'storage') {
      if (!s.capacity_gb) return '还没填写存储容量'
      return `容量 ${s.capacity_gb} GB · ${stockText(item, s)}`
    }
    if (!s.bandwidth_mbps) return '还没填写带宽'
    return `带宽 ${s.bandwidth_mbps} Mbps · ${stockText(item, s)}`
  }

  function bindingOk(item) {
    if (item.status !== 'on_sale') return true
    const s = specOf(item)
    if (item.resource_type === 'token') {
      const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
      return !!model && listedModel(model)
    }
    if (item.resource_type === 'compute') {
      const model = s.model || s.public_model
      return !!s.pool_id && listedPool(s.pool_id) && !!model && listedModel(model) && Number(s.gpu_count) > 0
    }
    if (item.resource_type === 'storage') return Number(s.capacity_gb) > 0 && (s.stock != null || reportShelf(item))
    if (item.resource_type === 'network') return Number(s.bandwidth_mbps) > 0 && (s.stock != null || reportShelf(item))
    return true
  }

  function orderBlock(item) {
    if (!item || item.status !== 'on_sale') return ''
    if (!item.delivery_ready) return '还不能交付，暂时不能下单'
    const needsModel = item.resource_type === 'token' || item.resource_type === 'compute'
    if (needsModel && !targetsLoaded.value) return '正在核对已启用的模型'
    if (!bindingOk(item)) return '关联的模型或资源没启用，暂时不能下单'
    const stock = stockState(item)
    if (STOCK_STATE_LABELS[stock.kind]) return `${stock.text}，暂时不能下单（不是售罄）`
    const blocked = []
    for (const hint of item.bind_hints || []) {
      if (hint.relation !== 'must_bind') continue
      const name = hint.target_name || hint.target_sku_code
      const target = items.value.find((x) => x.sku_code === hint.target_sku_code)
      if (!target) blocked.push(`「${name}」现在买不了`)
      else if (target.status !== 'on_sale') blocked.push(`「${name}」已下架`)
      else if (!target.delivery_ready) blocked.push(`「${name}」还不能交付`)
    }
    if (!blocked.length) return ''
    return `必须一起开通的${blocked.join('、')}，暂时不能下单`
  }

  function bundleBlock(item) {
    if (!item || item.status !== 'on_sale') return ''
    const problems = []
    for (const it of item.items || []) {
      const name = it.sku_name || it.sku_code
      const sku = skuByCode(it.sku_code)
      if (!sku) problems.push(`「${name}」不在可售商品里`)
      else if (sku.status !== 'on_sale') problems.push(`「${name}」已下架`)
      else if (!sku.delivery_ready) problems.push(`「${name}」还不能交付`)
      else {
        const block = orderBlock(sku)
        if (block) problems.push(`「${name}」${block}`)
      }
    }
    return problems.slice(0, 2).join('；')
  }

  onMounted(init)

  return reactive({
    items,
    bundles,
    scenarios,
    tenants,
    targets,
    targetsLoaded,
    error,
    notice,
    loading,
    scenarioFilter,
    canPickTenant,
    activeScenarios,
    activeScenarioCodes,
    skuByCode,
    setScenarioFilter,
    reload,
    loadTargets,
    orderTenantId,
    bindingLabel,
    bindingOk,
    orderBlock,
    bundleBlock,
  })
}
