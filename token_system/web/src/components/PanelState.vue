<template>
  <div class="panel-state" :aria-busy="busy ? 'true' : 'false'">
    <div v-if="busy" class="skeleton" data-panel-loading aria-hidden="true">
      <span v-for="n in lines" :key="n" class="skeleton-line" :style="{ width: 100 - ((n * 17) % 40) + '%' }"></span>
    </div>
    <template v-else>
      <div v-if="panel.status === 'error'" class="panel-err" role="alert" data-panel-error>
        <span>{{ label }}没有加载：{{ panel.error }}</span>
        <button class="btn secondary btn-sm" type="button" data-panel-retry @click="panel.load()">重试</button>
      </div>
      <slot v-if="panel.loaded" />
    </template>
  </div>
</template>

<script setup>
import { computed } from 'vue'

// One dashboard panel's loading, failure and retry. The content (the slot) only
// shows once something has loaded; a failed refresh keeps the old content under
// the error line.
const props = defineProps({
  panel: { type: Object, required: true },
  label: { type: String, default: '数据' },
  lines: { type: Number, default: 4 },
})

const busy = computed(() => !props.panel.loaded && (props.panel.status === 'idle' || props.panel.status === 'loading'))
</script>
