<template>
  <span class="ss-flag" aria-hidden="true">
    <span v-if="meta.svg" class="ss-flag-svg" v-html="meta.svg"></span>
    <span v-else class="ss-flag-fallback">{{ meta.letters }}</span>
  </span>
</template>

<script setup>
import { computed } from 'vue'
import { flagMeta } from '../flags'

const props = defineProps({
  code: { type: String, default: '' },
})

const meta = computed(() => flagMeta(props.code))
</script>
