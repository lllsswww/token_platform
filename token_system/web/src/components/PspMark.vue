<template>
  <span class="psp-mark" :class="'is-' + key" :title="title" aria-hidden="true">
    <svg v-if="key === 'wechat'" viewBox="0 0 24 24">
      <rect width="24" height="24" rx="6" fill="#07C160" />
      <path fill="#fff" d="M9.15 6.7c-3.4 0-6.15 2.25-6.15 5.02 0 1.57.88 2.97 2.26 3.9l-.4 1.86 2.02-1.03c.68.2 1.42.32 2.2.32.3 0 .6-.02.88-.06-.14-.5-.22-1.02-.22-1.56 0-2.96 2.94-5.36 6.56-5.36.2 0 .4.01.6.03C16.2 8.05 12.95 6.7 9.15 6.7Zm-2.28 3.22a.82.82 0 1 1 0-1.64.82.82 0 0 1 0 1.64Zm4.4 0a.82.82 0 1 1 0-1.64.82.82 0 0 1 0 1.64Z" />
      <path fill="#fff" d="M20.95 16.62c1.2-.8 1.92-1.98 1.92-3.3 0-2.32-2.24-4.2-5-4.2s-5 1.88-5 4.2 2.24 4.2 5 4.2c.56 0 1.1-.07 1.6-.2l1.74.8-.26-1.5Zm-6.12-3.76a.66.66 0 1 1 0-1.32.66.66 0 0 1 0 1.32Zm3.6 0a.66.66 0 1 1 0-1.32.66.66 0 0 1 0 1.32Z" />
    </svg>
    <svg v-else-if="key === 'alipay'" viewBox="0 0 24 24">
      <rect width="24" height="24" rx="6" fill="#1677FF" />
      <text x="12" y="16.6" text-anchor="middle" fill="#fff" font-size="11.5" font-weight="700" font-family="PingFang SC, Microsoft YaHei, Noto Sans SC, sans-serif">支</text>
    </svg>
    <svg v-else-if="key === 'manual'" viewBox="0 0 24 24">
      <rect width="24" height="24" rx="6" fill="#5B6B7A" />
      <path fill="#fff" d="M8.2 5.4h5.1l3.5 3.5v9.7c0 .55-.45 1-1 1H8.2c-.55 0-1-.45-1-1V6.4c0-.55.45-1 1-1Z" />
      <path fill="#5B6B7A" d="M13.1 5.7v3.1h3.1" />
      <path fill="none" stroke="#5B6B7A" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M9.2 13.1 11 14.9l3.8-3.8" />
    </svg>
    <span v-else class="psp-mark-fallback">{{ letter }}</span>
  </span>
</template>

<script setup>
import { computed } from 'vue'
import { pspMeta } from '../psp-options'

const props = defineProps({
  code: { type: String, default: '' },
})

const key = computed(() => String(props.code || '').trim().toLowerCase())
const title = computed(() => pspMeta(key.value).label)
const letter = computed(() => (key.value.slice(0, 1) || '?').toUpperCase())
</script>
