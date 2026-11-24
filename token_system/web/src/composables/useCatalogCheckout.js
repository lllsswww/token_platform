import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'

// The "open an order for one SKU or one bundle" dialog: price preview, tenant
// choice and order creation. The compose wizard reuses the same preview state
// (`openPreview`, `placeCompose`) for its last step.
//
// onPlaced: called after an order was created, before leaving for /orders.
export function useCatalogCheckout(data, { onPlaced } = {}) {
  const route = useRoute()
  const router = useRouter()

  const checkout = ref(null) // { mode: 'sku' | 'bundle', sku, bundle }
  const tenant = ref('')
  const preview = ref([])
  const previewError = ref('')
  const previewLoading = ref(false)
  const submitting = ref(false)
  const previewQuery = ref('')
  // Additional purchase. The query carries the instance id only; the page never
  // shows or sends a cluster name.
  const bindTo = computed(() => (typeof route.query.bind_to === 'string' ? route.query.bind_to.trim() : ''))
  const bindNote = computed(() => (bindTo.value ? `追加到已有实例 ${bindTo.value}。不能改到其他位置。` : ''))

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

  function previewSearch(query) {
    if (!bindTo.value) return query
    const q = new URLSearchParams(query)
    q.set('bind_to', bindTo.value)
    const id = data.orderTenantId(tenant.value)
    if (id) q.set('tenant_id', String(id))
    return q.toString()
  }

  async function openPreview(query) {
    previewQuery.value = query
    preview.value = []
    previewError.value = ''
    previewLoading.value = true
    try {
      const res = await api.previewPlan(previewSearch(query))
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
      const body = { tenant_id, ...buildBody() }
      if (bindTo.value) body.bind_to = bindTo.value
      const row = await api.createOrder(body)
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
    if (bindTo.value && checkout.value && previewQuery.value) openPreview(previewQuery.value)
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
    bindTo,
    bindNote,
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
