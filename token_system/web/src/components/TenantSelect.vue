<template>
  <SearchSelect
    :model-value="modelValue"
    :options="options"
    :placeholder="placeholder"
    :search-placeholder="searchPlaceholder"
    :disabled="disabled"
    :required="required"
    :clearable="clearable"
    :empty-label="emptyLabel"
    :empty-value="emptyValue"
    :number="number"
    :compact="compact"
    @update:model-value="emit('update:modelValue', $event)"
    @change="emit('change', $event)"
  />
</template>

<script setup>
import { computed } from 'vue'
import SearchSelect from './SearchSelect.vue'
import { tenantOptions } from '../select-options'

const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  tenants: { type: Array, default: () => [] },
  placeholder: { type: String, default: '选择租户' },
  searchPlaceholder: { type: String, default: '搜索租户名称' },
  disabled: Boolean,
  required: Boolean,
  clearable: Boolean,
  emptyLabel: { type: String, default: '全部租户' },
  emptyValue: { type: [String, Number], default: undefined },
  number: Boolean,
  compact: Boolean,
  showStatus: Boolean,
})

const emit = defineEmits(['update:modelValue', 'change'])

const options = computed(() => tenantOptions(props.tenants, { showStatus: props.showStatus }))
</script>
