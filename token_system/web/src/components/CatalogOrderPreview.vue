<template>
  <p v-if="loading" class="muted tiny" :style="loadingStyle || null">正在计算应付金额…</p>
  <div v-else-if="error" class="alert err">{{ error }}</div>
  <ul v-else class="step-list" style="margin:12px 0;">
    <li v-for="row in rows" :key="row.sku_code">
      <strong>{{ row.name || row.sku_code }}</strong>
      <span v-if="row.auto_bound" class="badge warn" style="margin-left:8px;">自动带上</span>
      <p class="muted tiny">
        {{ typeLabel(row.resource_type) }} · {{ row.billing_mode === 'subscription' ? '包月' : '按量' }}
        <template v-if="qtySuffix(row.quantity)">{{ qtySuffix(row.quantity) }}</template>
        · {{ formatMoney(row.amount || 0) }}
      </p>
    </li>
  </ul>
</template>

<script setup>
import { formatMoney, qtySuffix, typeLabel } from '../catalog-util'

// The priced lines of an order about to be created (checkout dialog and the
// last step of the compose wizard).
defineProps({
  rows: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
  error: { type: String, default: '' },
  loadingStyle: { type: String, default: '' },
})
</script>
