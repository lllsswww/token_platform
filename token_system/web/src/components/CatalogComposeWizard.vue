<template>
  <h2 class="section-label">自由搭配</h2>
  <div class="kind-switch wrap" role="tablist" aria-label="自由搭配步骤">
    <button v-for="(label, index) in compose.labels" :key="label" type="button" :class="{ 'is-on': compose.step === index }" :disabled="index > compose.step" @click="compose.goStep(index)">{{ index + 1 }}. {{ label }}</button>
  </div>
  <p class="plaza-note">{{ compose.note }}</p>
  <p v-if="compose.step < 3 && compose.blocked" class="tiny danger-text">{{ compose.blocked }}</p>
  <div v-if="compose.step < 3 && compose.options(compose.currentType).length" class="sku-grid">
    <button
      v-for="item in compose.options(compose.currentType)"
      :key="item.sku_code"
      type="button"
      class="sku-card is-button"
      :class="{ 'is-picked': compose.pick[compose.currentType] === item.sku_code }"
      @click="compose.choose(compose.currentType, item.sku_code)"
    >
      <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
      <div class="account-name">{{ item.name }}</div>
      <div class="muted tiny">{{ composeSpecLine(item) }}</div>
      <div class="sku-price" style="font-size:1.2rem;">
        <span class="cur">{{ item.price?.currency || 'CNY' }}</span>
        {{ priceText(item) }}
        <span class="unit">{{ priceUnit(item) }}</span>
      </div>
      <p v-if="item.inventory && !item.inventory.unlimited" class="muted tiny">还可卖 {{ item.inventory.available }} / {{ item.inventory.capacity }}</p>
    </button>
  </div>
  <div v-if="compose.step === 3">
    <div v-if="canPickTenant" style="margin:12px 0;">
      <label>开通到哪个租户</label>
      <TenantSelect v-model="tenant" :tenants="tenants" required placeholder="选择租户" />
    </div>
    <p class="muted tiny">{{ compose.sameAsBundle ? '没有改商品，将按原套餐下单。' : '按已选的三件商品下单。' }}</p>
    <CatalogOrderPreview :rows="co.preview" :loading="co.previewLoading" :error="co.previewError" />
    <div class="sku-price" style="font-size:22px;">应付 {{ formatMoney(co.previewTotal) }}</div>
  </div>
  <div class="actions" style="margin-top:14px;">
    <button v-if="compose.step > 0" class="btn secondary" type="button" @click="compose.prev()">上一步</button>
    <button v-if="compose.step < 3" class="btn" type="button" :disabled="!compose.canNext" @click="compose.next()">下一步</button>
    <button v-else class="btn" type="button" :disabled="co.previewLoading || !!co.previewError || co.submitting || !co.preview.length" @click="compose.placeOrder()">创建订单</button>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import CatalogOrderPreview from './CatalogOrderPreview.vue'
import TenantSelect from './TenantSelect.vue'
import { composeSpecLine, formatMoney, priceText, priceUnit, typeLabel } from '../catalog-util'

// The free-compose wizard (GPU, storage, network, confirm). `compose` is
// useCatalogCompose(), `co` is useCatalogCheckout() whose preview and order
// creation it shares.
const props = defineProps({
  compose: { type: Object, required: true },
  co: { type: Object, required: true },
  canPickTenant: { type: Boolean, default: false },
  tenants: { type: Array, default: () => [] },
})
const tenant = computed({
  get: () => props.co.tenant,
  set: (v) => props.co.setTenant(v),
})
</script>
