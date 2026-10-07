<template>
  <ul v-if="items.length" class="hbars" role="img" :aria-label="aria">
    <li v-for="item in items" :key="item.label">
      <div class="hbar-meta">
        <span class="hbar-name">{{ item.label }}</span>
        <span class="mono">{{ format(item.value) }}</span>
      </div>
      <div class="meter">
        <span :style="{ width: width(item.value) }"></span>
      </div>
    </li>
  </ul>
  <p v-else class="muted tiny">暂无数据</p>
</template>

<script setup>
import { computed } from 'vue'
import { intFmt } from '../dashboard-util'

const props = defineProps({
  items: { type: Array, default: () => [] },
  aria: { type: String, default: '横向条形图' },
  money: { type: Boolean, default: false },
})

const max = computed(() => Math.max(1, ...props.items.map((p) => Number(p.value) || 0)))

function width(v) {
  const n = Number(v) || 0
  if (n <= 0) return '0%'
  return `${Math.max(2, Math.round((n / max.value) * 100))}%`
}

function format(v) {
  if (props.money) {
    const n = Number(v)
    return Number.isFinite(n) ? n.toFixed(4) : '—'
  }
  return intFmt(v)
}
</script>
