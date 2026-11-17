import { computed, reactive, ref, watch } from 'vue'
import { outsideSaleWindow, stockState } from '../catalog-util'

export const COMPOSE_LABELS = ['GPU', '存储', '网络', '确认']
const COMPOSE_TYPES = ['compute', 'storage', 'network']

// The "free compose" wizard: pick one GPU, one storage and one network SKU,
// then confirm. `co` is the checkout state (preview and order creation are
// shared with the single-SKU dialog); `shelf` supplies the current tab;
// `setView` lets "adjust this bundle" switch to the compose tab (the console
// passes a version that also closes its editors).
export function useCatalogCompose(data, co, shelf, { setView }) {
  const step = ref(0)
  const pick = reactive({ compute: '', storage: '', network: '' })
  const origin = ref(null) // { bundleId, codes } when started from "adjust this bundle"

  function reason(item) {
    if (!item || item.status !== 'on_sale' || outsideSaleWindow(item)) return '未上架'
    if (!item.delivery_ready) return '还不能交付'
    if (item.billing_mode !== 'metered' && !item.price?.has_published) return '未发布价格'
    const stock = stockState(item)
    if (stock.kind === 'soldout') return '库存为 0'
    if (stock.blocks) return stock.text
    if (!data.bindingOk(item)) return '关联的模型或资源没启用'
    return ''
  }
  function options(type) {
    return data.items.filter((item) => item.resource_type === type && !reason(item))
  }
  function emptyReason(type) {
    const all = data.items.filter((item) => item.resource_type === type)
    if (!all.length) return '这一步没有可选商品。可能是未上架、受众不符、还不能交付、未发布价格，库存为 0，或库存未上报、已过期。'
    const reasons = [...new Set(all.map(reason).filter(Boolean))]
    return reasons.length ? `这一步没有可选商品：${reasons.join('、')}。` : '这一步没有可选商品。'
  }

  const currentType = computed(() => COMPOSE_TYPES[step.value] || '')
  const blocked = computed(() => {
    if (step.value >= 3) return ''
    const type = currentType.value
    const opts = options(type)
    if (!opts.length) return emptyReason(type)
    const picked = pick[type]
    if (picked && !opts.some((item) => item.sku_code === picked)) {
      const sku = data.items.find((item) => item.sku_code === picked)
      return `已选的商品现在不能买：${reason(sku) || '不可选'}`
    }
    return ''
  })
  const canNext = computed(() => {
    if (step.value >= 3 || blocked.value) return false
    const type = currentType.value
    return !!pick[type] && options(type).some((item) => item.sku_code === pick[type])
  })
  const sameAsBundle = computed(() => {
    const o = origin.value
    if (!o) return false
    const now = [pick.compute, pick.storage, pick.network].filter(Boolean).slice().sort()
    const prev = o.codes.slice().sort()
    return now.length === prev.length && now.every((code, index) => code === prev[index])
  })
  const note = computed(() => {
    if (step.value === 0) return '选一件 GPU。需要同时选择存储和网络，不会被限定成某一个商品编码。'
    if (step.value === 1) return '选一件存储。容量是这件商品自己的规格，不能在这里改数字。'
    if (step.value === 2) return '选一件网络。带宽是这件商品自己的规格，不能在这里改数字。'
    return '确认三件商品和应付金额。按量的 GPU 这次应付是 0，包月费用已经加总。'
  })

  function reset() {
    origin.value = null
    pick.compute = ''
    pick.storage = ''
    pick.network = ''
    step.value = 0
    co.resetPreview()
  }

  function openTab() {
    if (shelf.view !== 'compose') reset()
    setView('compose')
  }

  function choose(type, code) {
    pick[type] = code
    const start = COMPOSE_TYPES.indexOf(type)
    for (const later of COMPOSE_TYPES.slice(start + 1)) {
      const cur = pick[later]
      if (cur && !options(later).some((item) => item.sku_code === cur)) pick[later] = ''
    }
  }

  function adjustBundle(item) {
    const byType = {}
    for (const it of item.items || []) byType[it.resource_type] = it.sku_code
    origin.value = {
      bundleId: item.id,
      codes: (item.items || []).map((it) => it.sku_code).filter(Boolean),
    }
    pick.compute = byType.compute || ''
    pick.storage = byType.storage || ''
    pick.network = byType.network || ''
    step.value = 0
    setView('compose')
  }

  async function loadPreview() {
    if (sameAsBundle.value && origin.value) {
      await co.openPreview(`bundle_id=${origin.value.bundleId}`)
      return
    }
    const codes = [pick.compute, pick.storage, pick.network].filter(Boolean)
    if (codes.length !== 3) {
      co.preview = []
      co.previewError = '请先选齐 GPU、存储和网络。'
      return
    }
    await co.openPreview(`sku_code=${codes.map(encodeURIComponent).join(',')}&compose=1`)
  }

  function placeOrder() {
    return co.place(() => {
      if (sameAsBundle.value && origin.value) return { bundle_id: origin.value.bundleId }
      return {
        compose: true,
        items: [pick.compute, pick.storage, pick.network].map((sku_code) => ({ sku_code, quantity: '1' })),
      }
    })
  }

  function goStep(index) {
    step.value = index
  }
  function prev() {
    step.value -= 1
  }
  function next() {
    step.value += 1
  }

  watch(step, (s) => {
    if (shelf.view === 'compose' && s === 3) loadPreview()
  })

  return reactive({
    labels: COMPOSE_LABELS,
    step,
    pick,
    origin,
    currentType,
    blocked,
    canNext,
    sameAsBundle,
    note,
    options,
    reset,
    openTab,
    choose,
    adjustBundle,
    placeOrder,
    goStep,
    prev,
    next,
  })
}
