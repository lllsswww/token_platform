<template>
  <h2 class="section-label">套餐</h2>
  <div v-if="data.activeScenarios.length || shelf.hasOtherBundles" class="kind-switch wrap" role="tablist" aria-label="套餐场景">
    <button type="button" :class="{ 'is-on': data.scenarioFilter === 'all' }" @click="data.setScenarioFilter('all')">全部</button>
    <button v-for="sc in data.activeScenarios" :key="sc.code" type="button" :class="{ 'is-on': data.scenarioFilter === sc.code }" @click="data.setScenarioFilter(sc.code)">{{ sc.name }}</button>
    <button v-if="shelf.hasOtherBundles" type="button" :class="{ 'is-on': data.scenarioFilter === 'other' }" @click="data.setScenarioFilter('other')">其他</button>
  </div>
  <p v-if="shelf.activeScenarioSummary" class="plaza-note">{{ shelf.activeScenarioSummary }}</p>
  <p v-if="!shelf.filteredBundles.length" class="plaza-note">{{ shelf.bundleEmpty }}</p>
  <div v-else class="sku-grid">
    <CatalogBundleCard
      v-for="item in shelf.filteredBundles"
      :key="'b' + item.id"
      :item="item"
      :quote="bundleQuote(item, data.skuByCode)"
      :block="data.bundleBlock(item)"
      :order-label="orderLabel"
      :manage="manage"
      @order="emit('order', $event)"
      @adjust="emit('adjust', $event)"
      @edit="emit('edit', $event)"
      @toggle="emit('toggle', $event)"
    />
  </div>
</template>

<script setup>
import CatalogBundleCard from './CatalogBundleCard.vue'
import { bundleQuote } from '../catalog-util'

// The "套餐" block of the shelf: scenario filter and the bundle cards.
// `data` is useCatalogData(), `shelf` is useCatalogShelf(); `manage` turns on
// the edit/toggle actions (console only).
defineProps({
  data: { type: Object, required: true },
  shelf: { type: Object, required: true },
  orderLabel: { type: String, default: '下单这套' },
  manage: { type: Boolean, default: false },
})
const emit = defineEmits(['order', 'adjust', 'edit', 'toggle'])
</script>
