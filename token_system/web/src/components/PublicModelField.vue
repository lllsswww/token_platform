<template>
  <div>
    <label>{{ label }}</label>
    <SearchSelect
      :model-value="modelValue"
      :options="options"
      :placeholder="placeholder"
      search-placeholder="搜索已有对外名，或直接输入新名字"
      required
      allow-custom
      @update:model-value="emit('update:modelValue', $event)"
    />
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
import { loadMappedModels } from '../mapped-models'
import SearchSelect from './SearchSelect.vue'

const props = defineProps({
  modelValue: { type: String, default: '' },
  label: { type: String, default: '对外模型名' },
  placeholder: { type: String, default: '选择已有模型，或输入新名字' },
  kind: { type: String, default: 'kb' },
})
const emit = defineEmits(['update:modelValue'])

const models = ref([])

const options = computed(() => models.value.map((m) => ({
  value: m.name,
  label: m.name,
  hint: `${m.channels.join('、')}${m.pointsToAI ? ' · 已指到 AI' : ''}`,
  search: `${m.name} ${m.channels.join(' ')}`,
})))
const hint = computed(() => mappingHint(props.modelValue, models.value, props.kind))

async function loadModels() {
  let routes = []
  let channels = []
  if (hasCap('route.read')) {
    try { routes = (await api.listRoutes()).items || [] } catch { routes = [] }
  }
  if (hasCap('channel.read')) {
    try { channels = (await api.listChannels()).items || [] } catch { channels = [] }
  }
  if (routes.length) {
    models.value = groupMappedModels(routes, channels)
    return
  }
  try {
    models.value = (await loadMappedModels()).map((name) => ({ name, channels: [], pointsToAI: false, hasURL: false }))
  } catch {
    models.value = []
  }
}

onMounted(loadModels)
</script>
