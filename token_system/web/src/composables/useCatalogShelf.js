import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { SKU_TYPES, normalizeView } from '../catalog-util'
import { priceStatusOf } from '../sku-pricing'

function queryText(v) {
  return typeof v === 'string' ? v : ''
}
function statusFromQuery(v) {
  return v === 'off_sale' || v === 'all' ? v : 'on_sale'
}
function poolFromQuery(v) {
  const n = Number(typeof v === 'string' ? v : 0)
  return Number.isInteger(n) && n > 0 ? n : 0
}

// What is on the shelf right now: the selected tab (kept in `?view=`), the
// search box, the on-sale/off-sale filter (console only), and the SKUs and
// bundles that pass them. `surface` (catalog-surface.js) holds every rule that
// differs between the console shelf and the customer shop.
export function useCatalogShelf(data, surface) {
  const route = useRoute()
  const router = useRouter()

  const view = ref(normalizeView(route.query.view))
  // deep links: /catalog?q=<text>&status=off_sale|all&pool=<compute pool id>
  // (quick search, compute pools page)
  const keyword = ref(queryText(route.query.q))
  const shelfFilter = ref(statusFromQuery(route.query.status))
  // only SKUs that reference this compute pool (and bundles holding one); 0 = off
  const poolFilter = ref(poolFromQuery(route.query.pool))
  // price status filter of the console toolbar; '' = every status
  const priceFilter = ref('')

  function setView(next) {
    if (next !== view.value) view.value = next
    const query = { ...route.query }
    if (next === 'all') delete query.view
    else query.view = next
    const current = route.query.view
    const unchanged = next === 'all' ? current == null || current === '' : current === next
    if (!unchanged) router.replace({ path: '/catalog', query }).catch(() => {})
  }

  watch(() => route.query.view, (v) => {
    const next = normalizeView(v)
    if (next !== view.value) view.value = next
  })
  // the same page opened again with other deep-link values (quick search)
  watch(() => route.query.q, (v) => { keyword.value = queryText(v) })
  watch(() => route.query.status, (v) => { shelfFilter.value = statusFromQuery(v) })
  watch(() => route.query.pool, (v) => { poolFilter.value = poolFromQuery(v) })

  function clearPoolFilter() {
    poolFilter.value = 0
    const query = { ...route.query }
    delete query.pool
    router.replace({ path: '/catalog', query }).catch(() => {})
  }

  const bundleTabOn = computed(() => surface.bundleTabOn(view.value))
  const showCompose = computed(() => view.value === 'compose')
  const showBundles = computed(() => !showCompose.value && surface.showBundles(view.value))
  const showSkus = computed(() => !showCompose.value && surface.showSkus(view.value))
  const skuViewType = computed(() => (SKU_TYPES.includes(view.value) ? view.value : ''))

  function skuInShelf(item) {
    return surface.skuInShelf(item, shelfFilter.value)
  }
  function bundleInShelf(item) {
    return surface.bundleInShelf(item, shelfFilter.value)
  }
  function matchesKeyword(parts) {
    const q = keyword.value.trim().toLowerCase()
    if (!q) return true
    return parts.some((part) => String(part || '').toLowerCase().includes(q))
  }
  function bundleMatchesScenario(item) {
    const code = item.scenario_code || 'general'
    if (data.scenarioFilter === 'all') return true
    if (data.scenarioFilter === 'other') return !data.activeScenarioCodes.has(code)
    return code === data.scenarioFilter
  }

  const shelfSkus = computed(() => data.items.filter(skuInShelf))
  const shelfBundles = computed(() => data.bundles.filter(bundleInShelf))
  const poolSkuIds = computed(() => new Set(data.items.filter(refsPool).map((item) => item.id)))
  function refsPool(item) {
    return poolFilter.value > 0 && Number(item.spec?.pool_id) === poolFilter.value
  }
  const filteredSkus = computed(() => shelfSkus.value.filter((item) => {
    if (poolFilter.value && !refsPool(item)) return false
    if (skuViewType.value && item.resource_type !== skuViewType.value) return false
    if (priceFilter.value && priceStatusOf(item) !== priceFilter.value) return false
    return matchesKeyword([item.name, item.sku_code])
  }))
  const filteredBundles = computed(() => shelfBundles.value.filter((item) => {
    if (poolFilter.value && !(item.items || []).some((it) => poolSkuIds.value.has(it.sku_id))) return false
    if (!bundleMatchesScenario(item)) return false
    const parts = [item.name, item.scenario_name]
    for (const it of item.items || []) parts.push(it.sku_name, it.sku_code)
    return matchesKeyword(parts)
  }))
  const hasOtherBundles = computed(() => shelfBundles.value.some((item) => !data.activeScenarioCodes.has(item.scenario_code || 'general')))
  const activeScenarioSummary = computed(() => {
    const sc = data.activeScenarios.find((item) => item.code === data.scenarioFilter)
    return sc?.summary || ''
  })

  // header cards
  const onSale = computed(() => data.items.filter(surface.skuOnSale))
  const onSaleBundles = computed(() => data.bundles.filter((x) => x.status === 'on_sale'))
  const offShelfCount = computed(() => (
    data.items.filter((x) => x.status !== 'on_sale').length
    + data.bundles.filter((x) => x.status !== 'on_sale').length
  ))
  const hintCount = computed(() => data.items.reduce((n, x) => n + (x.bind_hints?.length || 0), 0))
  const pairHint = computed(() => (
    hintCount.value
      ? '买 GPU 时，必须的网络和存储会一起算进订单。'
      : '目前没有必须一起买的搭配。'
  ))

  const viewNote = computed(() => ({
    all: '套餐一次配齐；自由搭配自己选 GPU、存储和网络；单品用来只补其中一类。',
    bundle: '按场景挑选。一套里的商品会一起开通。',
    compose: '依次选择 GPU、存储和网络。确认时按已发布价格加总。',
    sku: '单品用来在已有资源之外单独扩容。只买存储或网络时，不会自动再带 GPU。',
    compute: '买 GPU 时，必须的网络和存储会自动加进订单，不用再单独找。',
    storage: '存储按容量卖。卖完就不能再下单。',
    network: '网络按带宽卖。卖完就不能再下单。',
  }[view.value] || ''))
  const bundleEmpty = computed(() => {
    if (keyword.value.trim() || poolFilter.value) return '没有符合条件的套餐。'
    return surface.bundleEmpty(shelfFilter.value)
  })
  const skuEmpty = computed(() => {
    if (keyword.value.trim() || skuViewType.value || priceFilter.value || poolFilter.value) return '没有符合条件的单品。'
    return surface.skuEmpty(shelfFilter.value)
  })

  function skuCount(type) {
    return shelfSkus.value.filter((item) => item.resource_type === type).length
  }
  // how many SKUs on the shelf (on/off-sale filter applied) have this price status
  function priceCount(status) {
    return shelfSkus.value.filter((item) => priceStatusOf(item) === status).length
  }

  return reactive({
    view,
    keyword,
    shelfFilter,
    priceFilter,
    poolFilter,
    clearPoolFilter,
    setView,
    bundleTabOn,
    showCompose,
    showBundles,
    showSkus,
    skuViewType,
    shelfSkus,
    shelfBundles,
    filteredSkus,
    filteredBundles,
    hasOtherBundles,
    activeScenarioSummary,
    onSale,
    onSaleBundles,
    offShelfCount,
    hintCount,
    pairHint,
    viewNote,
    bundleEmpty,
    skuEmpty,
    skuCount,
    priceCount,
  })
}
