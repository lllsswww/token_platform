<template>
  <div>
    <label>{{ label }}</label>
    <div class="field-stack">
      <select v-if="models.length" :value="selectValue" @change="onSelect">
        <option value="">从已有映射中选择</option>
        <option v-for="m in models" :key="m.name" :value="m.name">
          {{ m.name }} → {{ m.channels.join('、') }}{{ m.pointsToAI ? ' · 已指到 AI' : '' }}
        </option>
      </select>
      <input
        :value="modelValue"
        class="mono"
        required
        autocomplete="off"
        :placeholder="placeholder"
        @input="emit('update:modelValue', $event.target.value)"
      />
    </div>
    <p class="muted tiny" v-if="hint">{{ hint }}</p>
    <p class="muted tiny" v-else-if="!models.length">
      还没有映射，或当前账号看不到映射页。可以先手填一个对外名，保存后再到映射页把它指到 AI 渠道。
    </p>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import { groupMappedModels, mappingHint } from '../model-options'

const props = defineProps({
  modelValue: { type: String, default: '' },
  label: { type: String, default: '对外模型名' },
  placeholder: { type: String, default: '选择已有模型，或输入新名字' },
  kind: { type: String, default: 'kb' },
})
const emit = defineEmits(['update:modelValue'])

const models = ref([])

const selectValue = computed(() => {
  const name = String(props.modelValue || '').trim()
  return models.value.some((m) => m.name === name) ? name : ''
})
const hint = computed(() => mappingHint(props.modelValue, models.value, props.kind))

function onSelect(ev) {
  const v = ev.target.value
  if (v) emit('update:modelValue', v)
}

async function loadModels() {
  let routes = []
  let channels = []
  if (hasCap('route.read')) {
    try { routes = (await api.listRoutes()).items || [] } catch { routes = [] }
  }
  if (hasCap('channel.read')) {
    try { channels = (await api.listChannels()).items || [] } catch { channels = [] }
  }
  models.value = groupMappedModels(routes, channels)
}

onMounted(loadModels)
</script>
