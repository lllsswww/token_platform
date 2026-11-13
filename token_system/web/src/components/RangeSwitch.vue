<template>
  <div class="range-switch" role="group" aria-label="时间范围">
    <button
      v-for="r in USAGE_RANGES"
      :key="r.id"
      type="button"
      class="range-btn"
      :class="{ on: r.id === modelValue }"
      :aria-pressed="r.id === modelValue ? 'true' : 'false'"
      :data-range="r.id"
      @click="pick(r.id)"
    >{{ r.label }}</button>
  </div>
</template>

<script setup>
import { USAGE_RANGES } from '../usage-summary'

const props = defineProps({ modelValue: { type: String, required: true } })
const emit = defineEmits(['update:modelValue'])

function pick(id) {
  if (id !== props.modelValue) emit('update:modelValue', id)
}
</script>
