<template>
  <article class="sku-card is-bundle" :class="{ off: item.status !== 'on_sale' }">
    <header class="sku-card-head">
      <div>
        <div class="sku-type">{{ item.scenario_name || '套餐' }}</div>
        <div class="account-name">{{ item.name }}</div>
        <div class="muted tiny">{{ bundleSubtitle(item) }}</div>
      </div>
      <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
        {{ item.status === 'on_sale' ? '在售' : '已下架' }}
      </span>
    </header>
    <div class="offer-rows">
      <div v-for="it in item.items" :key="it.sku_code" class="offer-row">
        <strong>{{ it.sku_name || it.sku_code }}</strong>
        <span>{{ typeLabel(it.resource_type) }}{{ qtySuffix(it.quantity) }}</span>
      </div>
    </div>
    <div class="sku-price" style="font-size:1.35rem;">
      <template v-if="quote.showOpening">
        <span class="cur">{{ quote.currency }}</span>
        {{ formatMoney(quote.opening) }}
        <span class="unit">开通参考</span>
      </template>
      <template v-else-if="quote.metered && !quote.unpublished">开通后按用量计</template>
      <template v-else>确认时看应付</template>
    </div>
    <p class="muted tiny">{{ bundlePriceHint(quote) }}</p>
    <div v-for="h in item.bind_hints" :key="h.target_sku_code + h.relation" class="hint-chip">{{ h.hint }}</div>
    <p v-if="block" class="tiny danger-text">{{ block }}</p>
    <div class="actions" style="margin-top:auto; justify-content:flex-start;">
      <Can cap="order.write">
        <button
          v-if="item.status === 'on_sale'"
          class="btn btn-sm"
          type="button"
          :disabled="!!block"
          @click="emit('order', item)"
        >
          {{ orderLabel }}
        </button>
        <button
          v-if="canAdjustBundle(item)"
          class="btn secondary btn-sm"
          type="button"
          @click="emit('adjust', item)"
        >
          按这套调整
        </button>
      </Can>
      <Can v-if="manage" cap="bundle.write">
        <button class="btn link" type="button" @click="emit('edit', item)">编辑</button>
        <button class="btn link" type="button" @click="emit('toggle', item)">
          {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
        </button>
      </Can>
    </div>
  </article>
</template>

<script setup>
import Can from './Can.vue'
import { bundlePriceHint, bundleSubtitle, canAdjustBundle, formatMoney, qtySuffix, typeLabel } from '../catalog-util'

// One bundle card. `quote` is bundleQuote(item, skuByCode); `block` is the
// reason it cannot be ordered ('' = it can); `manage` shows the shelf
// actions (console only).
defineProps({
  item: { type: Object, required: true },
  quote: { type: Object, required: true },
  block: { type: String, default: '' },
  orderLabel: { type: String, default: '下单这套' },
  manage: { type: Boolean, default: false },
})
const emit = defineEmits(['order', 'adjust', 'edit', 'toggle'])
</script>
