<template>
  <div v-if="series.length" class="bars" role="img" :aria-label="aria">
    <div v-for="p in series" :key="p.key || p.label" class="bar-col">
      <span class="bar-val">{{ p.value ? compact(p.value) : '' }}</span>
      <div class="bar-track">
        <div class="bar-fill" :style="barStyle(p.value)" :title="`${p.label} ${intFmt(p.value)}`"></div>
      </div>
      <span class="bar-label">{{ p.label }}</span>
    </div>
  </div>
  <p v-else class="muted tiny">暂无数据</p>
</template>

<script setup>
import { computed } from 'vue'
import { intFmt } from '../dashboard-util'

const props = defineProps({
  series: { type: Array, default: () => [] },
  aria: { type: String, default: '柱状图' },
})

const max = computed(() => Math.max(1, ...props.series.map((p) => Number(p.value) || 0)))

function barStyle(v) {
  const n = Number(v) || 0
  if (n <= 0) return { height: '0%', minHeight: '0' }
  return { height: `${Math.round((n / max.value) * 100)}%`, minHeight: '2px' }
}

function compact(v) {
  const n = Number(v) || 0
  if (n >= 1000000) return `${(n / 1000000).toFixed(1)}M`
  if (n >= 10000) return `${(n / 1000).toFixed(1)}k`
  return intFmt(n)
}
</script>
