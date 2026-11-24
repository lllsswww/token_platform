<template>
  <CatalogHero :loading="data.loading" :shelf="shelf" />

  <section class="card">
    <div v-if="data.error" class="alert err">{{ data.error }}</div>
    <div v-if="data.notice" class="alert ok">{{ data.notice }}</div>

    <div class="kind-switch wrap" role="tablist" aria-label="商品范围">
      <button type="button" role="tab" :aria-selected="shelf.bundleTabOn" :class="{ 'is-on': shelf.bundleTabOn }" @click="shelf.setView('bundle')">套餐 {{ shelf.shelfBundles.length }}</button>
      <button type="button" role="tab" :aria-selected="shelf.view === 'compose'" :class="{ 'is-on': shelf.view === 'compose' }" @click="compose.openTab()">自由搭配</button>
      <button type="button" role="tab" :aria-selected="singleTabOn" :class="{ 'is-on': singleTabOn }" @click="shelf.setView('sku')">单品 {{ shelf.shelfSkus.length }}</button>
    </div>
    <p v-if="co.bindTo" class="plaza-note" data-bind-to>
      正在为已有实例 {{ co.bindTo }} 追加购买。新买的资源跟这台实例走，这里不能另选位置。
      <router-link to="/catalog">取消追加</router-link>
    </p>

    <div class="toolbar">
      <label class="inline-filter grow">
        搜索
        <input v-model="shelf.keyword" placeholder="搜索名称或商品编码" autocomplete="off" />
      </label>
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
          order-label="选这套"
          @order="co.openBundle($event)"
          @adjust="compose.adjustBundle($event)"
        />
      </template>

      <template v-if="shelf.showSkus">
        <CatalogSkuShelf
          :data="data"
          :shelf="shelf"
          order-label="立即开通"
          @order="co.openSku($event)"
        />
      </template>
    </template>
  </section>

  <CatalogCheckoutDialog :co="co" :can-pick-tenant="data.canPickTenant" :tenants="data.tenants" />
</template>

<script setup>
// Customer side of /catalog (商品广场): browse bundles and single SKUs that
// are on sale and deliverable, compose a GPU + storage + network set, and
// open an order for the signed-in tenant. Shelf management is the console's
// business (ConsoleCatalog.vue); both use the same shared components.
import { computed } from 'vue'
import { portalSurface } from '../catalog-surface'
import CatalogBundleShelf from '../components/CatalogBundleShelf.vue'
import CatalogCheckoutDialog from '../components/CatalogCheckoutDialog.vue'
import CatalogComposeWizard from '../components/CatalogComposeWizard.vue'
import CatalogHero from '../components/CatalogHero.vue'
import CatalogSkuShelf from '../components/CatalogSkuShelf.vue'
import { useCatalogCheckout } from '../composables/useCatalogCheckout'
import { useCatalogCompose } from '../composables/useCatalogCompose'
import { useCatalogData } from '../composables/useCatalogData'
import { useCatalogShelf } from '../composables/useCatalogShelf'

const data = useCatalogData(portalSurface)
const shelf = useCatalogShelf(data, portalSurface)
const co = useCatalogCheckout(data, { onPlaced: () => compose.reset() })
const compose = useCatalogCompose(data, co, shelf, { setView: shelf.setView })
const singleTabOn = computed(() => portalSurface.portalTab(shelf.view) === 'single')
</script>
