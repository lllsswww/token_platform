<template>
  <CatalogHero :loading="data.loading" :shelf="shelf" />

  <section class="card">
    <div v-if="data.error" class="alert err">{{ data.error }}</div>
    <div v-if="data.notice" class="alert ok">{{ data.notice }}</div>

    <div class="kind-switch wrap" role="tablist" aria-label="商品范围">
      <button type="button" role="tab" :aria-selected="shelf.view === 'all'" :class="{ 'is-on': shelf.view === 'all' }" @click="setView('all')">全部</button>
      <button type="button" role="tab" :aria-selected="shelf.bundleTabOn" :class="{ 'is-on': shelf.bundleTabOn }" @click="setView('bundle')">套餐 {{ shelf.shelfBundles.length }}</button>
      <button type="button" role="tab" :aria-selected="shelf.view === 'compose'" :class="{ 'is-on': shelf.view === 'compose' }" @click="compose.openTab()">自由搭配</button>
      <button type="button" role="tab" :aria-selected="shelf.view === 'compute'" :class="{ 'is-on': shelf.view === 'compute' }" @click="setView('compute')">GPU {{ shelf.skuCount('compute') }}</button>
      <button type="button" role="tab" :aria-selected="shelf.view === 'storage'" :class="{ 'is-on': shelf.view === 'storage' }" @click="setView('storage')">存储 {{ shelf.skuCount('storage') }}</button>
      <button type="button" role="tab" :aria-selected="shelf.view === 'network'" :class="{ 'is-on': shelf.view === 'network' }" @click="setView('network')">网络 {{ shelf.skuCount('network') }}</button>
    </div>

    <div class="toolbar">
      <Can cap="sku.write">
        <button class="btn" type="button" @click="startCreate">上架单品</button>
      </Can>
      <Can cap="bundle.write">
        <button class="btn secondary" type="button" @click="startCreateBundle">编排套餐</button>
      </Can>
      <label class="inline-filter">
        状态
        <select v-model="shelf.shelfFilter" aria-label="上架状态">
          <option value="on_sale">在售</option>
          <option value="off_sale">已下架{{ shelf.offShelfCount ? `（${shelf.offShelfCount}）` : '' }}</option>
          <option value="all">全部</option>
        </select>
      </label>
      <label class="inline-filter">
        价格
        <select v-model="shelf.priceFilter" aria-label="价格状态">
          <option value="">全部</option>
          <option v-for="s in PRICE_STATUS_ORDER" :key="s" :value="s">{{ priceStatusLabel(s) }}（{{ shelf.priceCount(s) }}）</option>
        </select>
      </label>
      <label class="inline-filter grow">
        搜索
        <input v-model="shelf.keyword" placeholder="搜索名称或商品编码" autocomplete="off" />
      </label>
    </div>
    <p v-if="shelf.poolFilter" class="plaza-note" data-pool-filter>
      只显示引用算力池 #{{ shelf.poolFilter }} 的商品和含这些商品的套餐。
      <button type="button" class="btn secondary btn-sm" data-pool-filter-clear @click="shelf.clearPoolFilter()">查看全部</button>
    </p>

    <div ref="editorEl">
      <CatalogSkuEditor
        v-if="skuEditing"
        :key="editorKey"
        :item="skuItem"
        :targets="data.targets"
        :price-status="skuItem ? livePriceStatus(skuItem) : ''"
        :draft="draftForKind('sku')"
        @start="clearBanners"
        @fail="data.error = $event"
        @saved="onSkuSaved"
        @pricing="openPricing(skuItem, true)"
        @cancel="skuEditing = false"
      />
      <CatalogBundleEditor
        v-if="bundleEditing"
        :key="editorKey"
        :item="bundleItem"
        :skus="data.items"
        :bundles="data.bundles"
        :scenarios="data.scenarios"
        :reload="data.reload"
        :draft="draftForKind('bundle')"
        @start="clearBanners"
        @fail="data.error = $event"
        @notice="data.notice = $event"
        @saved="onBundleSaved"
        @cancel="bundleEditing = false"
      />
      <SkuPricing
        v-if="pricingItem"
        :key="pricingItem.id"
        :sku="pricingItem"
        :price-status="livePriceStatus(pricingItem)"
        :draft="draftForKind('price')"
        @changed="onPricingChanged"
        @close="pricingItem = null"
      />
    </div>

    <p v-if="data.loading" class="muted">正在整理商品…</p>

    <template v-else>
      <template v-if="shelf.showCompose">
        <CatalogComposeWizard :compose="compose" :co="co" :can-pick-tenant="data.canPickTenant" :tenants="data.tenants" />
      </template>

      <template v-if="shelf.showBundles">
        <CatalogBundleShelf
          :data="data"
          :shelf="shelf"
          order-label="下单这套"
          manage
          @order="co.openBundle($event)"
          @adjust="compose.adjustBundle($event)"
          @edit="startEditBundle"
          @toggle="toggleBundleShelf"
        />
      </template>

      <template v-if="shelf.showSkus">
        <CatalogSkuShelf
          :data="data"
          :shelf="shelf"
          order-label="下单开通"
          manage
          @order="co.openSku($event)"
          @edit="startEdit"
          @toggle="toggleShelf"
          @remove="remove"
          @pricing="openPricing($event)"
        />
      </template>
    </template>

    <DraftDock
      :drafts="formDrafts"
      :hidden="!!(skuEditing || bundleEditing || pricingItem)"
      @open="resumeCatalog"
      @drop="dropCatalogDraft"
    />
  </section>

  <CatalogCheckoutDialog :co="co" :can-pick-tenant="data.canPickTenant" :tenants="data.tenants" />
</template>

<script setup>
// Console side of /catalog: the platform operator manages the shelf (SKUs,
// bundles, scenarios) and may open orders on behalf of a tenant. The customer
// shop is PortalShop.vue; both use the same shared components.
import { defineAsyncComponent, nextTick, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { consoleSurface } from '../catalog-surface'
import { PRICE_STATUS_ORDER, priceStatusLabel, priceStatusOf } from '../sku-pricing'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import CatalogBundleShelf from '../components/CatalogBundleShelf.vue'
import CatalogCheckoutDialog from '../components/CatalogCheckoutDialog.vue'
import CatalogComposeWizard from '../components/CatalogComposeWizard.vue'
import CatalogHero from '../components/CatalogHero.vue'
import CatalogSkuShelf from '../components/CatalogSkuShelf.vue'
import { useCatalogCheckout } from '../composables/useCatalogCheckout'
import { useCatalogCompose } from '../composables/useCatalogCompose'
import { useCatalogData } from '../composables/useCatalogData'
import { useCatalogShelf } from '../composables/useCatalogShelf'
import { useConfirm } from '../composables/useConfirm'
import { splitDraftSlot, useFormDrafts } from '../composables/formDraft'
import { useToast } from '../composables/useToast'

// The editors open on a click and only the console needs them: keep them out of the page chunk.
const CatalogSkuEditor = defineAsyncComponent(() => import('../components/CatalogSkuEditor.vue'))
const CatalogBundleEditor = defineAsyncComponent(() => import('../components/CatalogBundleEditor.vue'))
const SkuPricing = defineAsyncComponent(() => import('../components/SkuPricing.vue'))

const { ask } = useConfirm()
const toast = useToast()

const data = useCatalogData(consoleSurface)
const shelf = useCatalogShelf(data, consoleSurface)
const co = useCatalogCheckout(data, { onPlaced: () => compose.reset() })
const compose = useCatalogCompose(data, co, shelf, { setView })

const editorEl = ref(null)
const skuEditing = ref(false)
const skuItem = ref(null)
const bundleEditing = ref(false)
const bundleItem = ref(null)
const editorKey = ref(0)
const pricingItem = ref(null)
const pendingDraft = ref(null)
const route = useRoute()

const catalogDraftBook = useFormDrafts('catalog')
const formDrafts = catalogDraftBook.drafts

function draftForKind(kind) {
  const entry = pendingDraft.value
  if (!entry) return null
  return splitDraftSlot(entry.slot).kind === kind ? entry : null
}

function dropCatalogDraft(entry) {
  catalogDraftBook.drop(entry?.slot)
}

function resumeCatalog(entry) {
  pendingDraft.value = entry
  const { kind } = splitDraftSlot(entry.slot)
  if (kind === 'sku') {
    bundleEditing.value = false
    pricingItem.value = null
    skuItem.value = null
    editorKey.value += 1
    skuEditing.value = true
    data.loadTargets()
    scrollEditor()
  } else if (kind === 'bundle') {
    skuEditing.value = false
    pricingItem.value = null
    bundleItem.value = null
    editorKey.value += 1
    bundleEditing.value = true
    scrollEditor()
  } else if (kind === 'price') {
    const item = data.items.find((x) => x.id === entry.payload?.sku_id)
    if (item) openPricing(item)
  }
}

// Changing the tab closes whichever editor is open.
function setView(next) {
  if (next !== shelf.view) {
    skuEditing.value = false
    bundleEditing.value = false
    pricingItem.value = null
  }
  shelf.setView(next)
}

// The price status of a SKU as of the latest reload (the object the editor or
// the panel holds can be older than the list).
function livePriceStatus(item) {
  const fresh = data.items.find((x) => x.id === item.id)
  return priceStatusOf(fresh || item)
}

// `keepEditor`: opened from the SKU form's "去定价" link, so the form stays.
function openPricing(item, keepEditor = false) {
  if (!item) return
  pendingDraft.value = null
  clearBanners()
  if (!keepEditor) {
    skuEditing.value = false
    bundleEditing.value = false
  }
  pricingItem.value = data.items.find((x) => x.id === item.id) || item
  scrollEditor()
}

async function onPricingChanged() {
  await data.reload()
}

// /catalog?pricing=<sku_code> (the price overview links here) opens the panel
// once the list has loaded.
let pricingFromQuery = typeof route.query.pricing === 'string' ? route.query.pricing : ''
watch(() => data.loading, (loading) => {
  if (loading || !pricingFromQuery) return
  const code = pricingFromQuery
  pricingFromQuery = ''
  const item = data.items.find((x) => x.sku_code === code)
  if (item) openPricing(item)
  else data.error = `没有找到商品 ${code}。`
}, { immediate: true })

function scrollEditor() {
  nextTick(() => editorEl.value?.scrollIntoView({ behavior: 'smooth', block: 'start' }))
}

function clearBanners(scope) {
  data.error = ''
  if (scope !== 'error') data.notice = ''
}

async function onSkuSaved(message) {
  data.notice = message
  skuEditing.value = false
  await data.reload()
}

async function onBundleSaved(message) {
  data.notice = message
  bundleEditing.value = false
  await data.reload()
}

function startCreate() {
  pendingDraft.value = null
  clearBanners()
  bundleEditing.value = false
  if (shelf.view === 'bundle') setView('all')
  skuItem.value = null
  editorKey.value += 1
  skuEditing.value = true
  data.loadTargets()
  scrollEditor()
}

function startEdit(item) {
  pendingDraft.value = null
  clearBanners()
  bundleEditing.value = false
  skuItem.value = item
  editorKey.value += 1
  skuEditing.value = true
  data.loadTargets()
  scrollEditor()
}

function startCreateBundle() {
  pendingDraft.value = null
  clearBanners()
  skuEditing.value = false
  bundleItem.value = null
  editorKey.value += 1
  setView('bundle')
  bundleEditing.value = true
  scrollEditor()
}

function startEditBundle(item) {
  pendingDraft.value = null
  clearBanners()
  skuEditing.value = false
  bundleItem.value = item
  editorKey.value += 1
  bundleEditing.value = true
  scrollEditor()
}

async function toggleShelf(item) {
  data.error = ''
  try {
    await api.updateSKU(item.id, {
      sku_code: item.sku_code,
      name: item.name,
      resource_type: item.resource_type,
      delivery_mode: item.delivery_mode,
      billing_mode: item.billing_mode,
      bill_unit: item.bill_unit,
      spec: item.spec,
      status: item.status === 'on_sale' ? 'off_sale' : 'on_sale',
      delivery_ready: !!item.delivery_ready,
    })
    data.notice = item.status === 'on_sale'
      ? '已下架。默认只显示在售，切到「已下架」可以重新上架。'
      : '已重新上架。切回「在售」就能看到。'
    await data.reload()
  } catch (e) {
    toast.error(e)
    // the server refuses to list a subscription SKU without a price: go fix it
    if (e?.code === 'SKU_PRICE_MISSING') openPricing(item)
  }
}

function bundlePayload(item, overrides = {}) {
  return {
    name: overrides.name ?? item.name,
    status: overrides.status ?? item.status,
    bundle_type: item.bundle_type || 'standard',
    scenario_code: overrides.scenario_code ?? (item.scenario_code || 'general'),
    duration_months: Number(overrides.duration_months ?? item.duration_months) || 0,
    price_mode: item.price_mode || 'sum',
    items: (item.items || []).map((it) => ({
      sku_id: it.sku_id,
      quantity: String(it.quantity || '1'),
    })),
  }
}

async function toggleBundleShelf(item) {
  data.error = ''
  const next = item.status === 'on_sale' ? 'off_sale' : 'on_sale'
  try {
    await api.updateBundle(item.id, bundlePayload(item, { status: next }))
    data.notice = next === 'off_sale'
      ? '套餐已下架。默认只显示在售，切到「已下架」可以再上架。'
      : '套餐已重新上架。切回「在售」就能看到。'
    await data.reload()
  } catch (e) {
    data.error = e.message
  }
}

async function remove(item) {
  const ok = await ask({
    level: 'danger',
    title: '删除商品',
    message: `删除「${item.name}」？`,
    impact: ['历史订单仍保留商品编码。', '还没释放的资源，先到「我的资源」释放。'],
    expect: item.sku_code || item.name,
    confirmText: '删除',
  })
  if (!ok) return
  data.error = ''
  data.notice = ''
  try {
    await api.deleteSKU(item.id)
    data.notice = '已删除'
    await data.reload()
  } catch (e) {
    toast.error(e)
  }
}
</script>
