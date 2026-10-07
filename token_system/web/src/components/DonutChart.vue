<template>
  <div v-if="total > 0" class="donut-wrap">
    <div class="donut" :style="{ background: gradient }" role="img" :aria-label="label">
      <div class="donut-hole">
        <strong>{{ totalLabel }}</strong>
        <span>{{ center }}</span>
      </div>
    </div>
    <ul class="donut-legend">
      <li v-for="s in painted" :key="s.label">
        <i :style="{ background: s.color }"></i>
        <span>{{ s.label }}</span>
        <b>{{ intFmt(s.value) }}</b>
      </li>
    </ul>
  </div>
  <p v-else class="muted tiny">暂无数据</p>
</template>

<script setup>
import { computed } from 'vue'
import { intFmt } from '../dashboard-util'

const PALETTE = ['#1f7a5c', '#2d5d68', '#8a6d1a', '#b42318', '#5a8ca8', '#8b939e']

const props = defineProps({
  slices: { type: Array, default: () => [] },
  center: { type: String, default: '合计' },
  aria: { type: String, default: '环形图' },
})

const painted = computed(() => props.slices
  .filter((s) => Number(s.value) > 0)
  .map((s, i) => ({ ...s, color: s.color || PALETTE[i % PALETTE.length] })))

const total = computed(() => painted.value.reduce((n, s) => n + Number(s.value || 0), 0))
const totalLabel = computed(() => intFmt(total.value))

const gradient = computed(() => {
  let cursor = 0
  const parts = painted.value.map((s, i, arr) => {
    const start = cursor
    cursor += (Number(s.value) / total.value) * 100
    const end = i === arr.length - 1 ? 100 : cursor
    return `${s.color} ${start}% ${end}%`
  })
  return `conic-gradient(${parts.join(',')})`
})

const label = computed(() => `${props.aria}，${painted.value.map((s) => `${s.label} ${s.value}`).join('，')}`)
</script>
