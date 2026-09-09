<template>
  <slot v-if="ok" />
</template>

<script setup>
import { computed } from 'vue'
import { hasCap, hasAny } from '../auth'

const props = defineProps({
  cap: { type: String, default: '' },
  any: { type: Array, default: null },
})

const ok = computed(() => {
  if (props.any && props.any.length) return hasAny(props.any)
  if (props.cap) return hasCap(props.cap)
  return false
})
</script>
