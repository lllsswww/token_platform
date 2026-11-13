<template>
  <h2 class="section-label">单品</h2>
  <p v-if="!shelf.filteredSkus.length" class="plaza-note">{{ shelf.skuEmpty }}</p>
  <div v-else class="sku-grid">
    <CatalogSkuCard
      v-for="item in shelf.filteredSkus"
      :key="item.id"
      :item="item"
      :binding-text="data.bindingLabel(item)"
      :binding-ok="data.bindingOk(item)"
      :order-block="data.orderBlock(item)"
      :order-label="orderLabel"
      :manage="manage"
      @order="emit('order', $event)"
      @edit="emit('edit', $event)"
      @toggle="emit('toggle', $event)"
      @remove="emit('remove', $event)"
      @pricing="emit('pricing', $event)"
    />
  </div>
</template>

<script setup>
import CatalogSkuCard from './CatalogSkuCard.vue'

// The "单品" block of the shelf. `data` is useCatalogData(), `shelf` is
// useCatalogShelf(); `manage` turns on the edit/toggle/delete actions
// (console only).
defineProps({
  data: { type: Object, required: true },
  shelf: { type: Object, required: true },
  orderLabel: { type: String, default: '下单开通' },
  manage: { type: Boolean, default: false },
})
const emit = defineEmits(['order', 'edit', 'toggle', 'remove', 'pricing'])
</script>
