<template>
  <article class="sku-card" :class="{ off: item.status !== 'on_sale' }">
    <header class="sku-card-head">
      <div>
        <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
        <div class="account-name">{{ item.name }}</div>
        <div class="muted tiny mono">{{ item.sku_code }} · {{ billLabel(item.billing_mode) }}</div>
        <div class="tiny" :class="bindingOk ? 'muted' : ''">
          {{ bindingText }}
          <span v-if="item.status === 'on_sale' && !bindingOk" class="badge warn">还没配齐</span>
        </div>
      </div>
      <div style="display:flex; flex-direction:column; align-items:flex-end; gap:6px;">
        <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
          {{ item.status === 'on_sale' ? '在售' : '已下架' }}
        </span>
        <span v-if="audienceLabel(item.audience)" class="badge">{{ audienceLabel(item.audience) }}</span>
        <span v-if="!item.delivery_ready" class="badge warn">还不能交付</span>
        <span v-if="manage" class="badge" :class="priceStatusTone(priceStatusOf(item))" data-price-status>
          价格{{ priceStatusLabel(priceStatusOf(item)) }}
        </span>
      </div>
    </header>
    <div class="sku-price">
      <span class="cur">{{ item.price?.currency || 'CNY' }}</span>
      {{ priceText(item) }}
      <span class="unit">{{ priceUnit(item) }}</span>
    </div>
    <p class="muted tiny">{{ item.price?.price_hint || '还没有发布价格' }}</p>
    <div v-if="stock.kind !== 'none'" class="muted tiny" data-stock :data-stock-kind="stock.kind">
      <span v-if="stock.kind === 'unreported' || stock.kind === 'stale' || stock.kind === 'unavailable'" class="badge warn">{{ stock.text }}</span>
      <span v-else-if="stock.kind === 'soldout'" class="badge off">{{ stock.text }}</span>
      <template v-else>{{ stock.text }}</template>
      <div v-if="stock.kind === 'ok' && !reportStock" class="meter" :class="{ warn: item.inventory.available <= 1 }">
        <span :style="{ width: invPct(item) + '%' }"></span>
      </div>
    </div>
    <div v-for="h in item.bind_hints" :key="h.target_sku_code + h.relation" class="hint-chip">{{ h.hint }}</div>
    <p v-if="orderBlock" class="tiny danger-text">{{ orderBlock }}</p>
    <div class="actions" style="margin-top:auto; justify-content:flex-start;">
      <Can cap="order.write">
        <button
          v-if="item.status === 'on_sale'"
          class="btn btn-sm"
          type="button"
          :disabled="!!orderBlock"
          @click="emit('order', item)"
        >
          {{ orderLabel }}
        </button>
      </Can>
      <Can v-if="manage" cap="price.read">
        <button class="btn link" type="button" @click="emit('pricing', item)">定价</button>
      </Can>
      <Can v-if="manage" cap="sku.write">
        <button class="btn link" type="button" @click="emit('edit', item)">编辑</button>
        <button class="btn link" type="button" @click="emit('toggle', item)">
          {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
        </button>
        <button v-if="item.deletable" class="btn link" type="button" @click="emit('remove', item)">删除</button>
        <span v-else-if="item.refs?.live" class="muted tiny">还有开通中的实例，先释放再删</span>
        <span v-else class="muted tiny">先从套餐或搭配规则里去掉</span>
      </Can>
    </div>
  </article>
</template>

<script setup>
import Can from './Can.vue'
import { computed } from 'vue'
import { audienceLabel, billLabel, invPct, isReportStock, priceText, priceUnit, stockState, typeLabel } from '../catalog-util'
import { priceStatusLabel, priceStatusOf, priceStatusTone } from '../sku-pricing'

// One single-SKU card. `orderBlock` is the reason the SKU cannot be ordered
// ('' = it can); `manage` shows the shelf-management actions (console only).
const props = defineProps({
  item: { type: Object, required: true },
  bindingText: { type: String, default: '' },
  bindingOk: { type: Boolean, default: true },
  orderBlock: { type: String, default: '' },
  orderLabel: { type: String, default: '下单开通' },
  manage: { type: Boolean, default: false },
})
const emit = defineEmits(['order', 'edit', 'toggle', 'remove', 'pricing'])
const stock = computed(() => stockState(props.item))
const reportStock = computed(() => isReportStock(props.item))
</script>
