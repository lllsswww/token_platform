import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'

// The "open an order for one SKU or one bundle" dialog: price preview, tenant
// choice and order creation. The compose wizard reuses the same preview state
// (`openPreview`, `placeCompose`) for its last step.
//
// onPlaced: called after an order was created, before leaving for /orders.
export function useCatalogCheckout(data, { onPlaced } = {}) {
  const router = useRouter()

  const checkout = ref(null) // { mode: 'sku' | 'bundle', sku, bundle }
  const tenant = ref('')
  const preview = ref([])
  const previewError = ref('')
  const previewLoading = ref(false)
  const submitting = ref(false)

  const previewTotal = computed(() => preview.value.reduce((n, x) => n + Number(x.amount || 0), 0))
  const title = computed(() => {
    if (!checkout.value) return ''
    if (checkout.value.mode === 'bundle') return `开通套餐「${checkout.value.bundle.name}」`
    return `开通「${checkout.value.sku.name}」`
  })

  function resetPreview() {
    preview.value = []
    previewError.value = ''
  }

  async function openPreview(query) {
    preview.value = []
    previewError.value = ''
    previewLoading.value = true
    if (data.canPickTenant && !tenant.value && data.tenants[0]) {
      tenant.value = String(data.tenants[0].id)
    }
    try {
      const res = await api.previewPlan(query)
      preview.value = res.items || []
      if (!preview.value.length) previewError.value = '这单里没有可开通的商品。'
    } catch (e) {
      previewError.value = e.message
    } finally {
      previewLoading.value = false
    }
  }

  async function openSku(item) {
    if (data.orderBlock(item)) return
    checkout.value = { mode: 'sku', sku: item, bundle: null }
    await openPreview(`sku_code=${encodeURIComponent(item.sku_code)}`)
  }

  async function openBundle(item) {
    if (data.bundleBlock(item)) return
    checkout.value = { mode: 'bundle', sku: null, bundle: item }
    await openPreview(`bundle_id=${item.id}`)
  }

  // Create the order for `body` (without tenant_id). Returns false and leaves
  // the reason in previewError when it could not be placed.
  async function place(buildBody) {
    const tenant_id = data.orderTenantId(tenant.value)
    if (!tenant_id) {
      previewError.value = '请选择要开通的租户。'
      return
    }
    submitting.value = true
    previewError.value = ''
    try {
      const row = await api.createOrder({ tenant_id, ...buildBody() })
      data.notice = `已创建 ${row.order_no}。请到订单里完成支付。`
      checkout.value = null
      if (onPlaced) onPlaced()
      router.push('/orders')
    } catch (e) {
      previewError.value = e.message
    } finally {
      submitting.value = false
    }
  }

  function placeOrder() {
    return place(() => (checkout.value.mode === 'bundle'
      ? { bundle_id: checkout.value.bundle.id }
      : { sku_code: checkout.value.sku.sku_code }))
  }

  function close() {
    checkout.value = null
  }
  function setTenant(v) {
    tenant.value = v
  }

  function onKey(ev) {
    if (ev.key === 'Escape' && checkout.value) checkout.value = null
  }
  onMounted(() => window.addEventListener('keydown', onKey))
  onUnmounted(() => window.removeEventListener('keydown', onKey))

  return reactive({
    checkout,
    tenant,
    preview,
    previewError,
    previewLoading,
    submitting,
    previewTotal,
    title,
    resetPreview,
    openPreview,
    openSku,
    openBundle,
    place,
    placeOrder,
    close,
    setTenant,
  })
}
