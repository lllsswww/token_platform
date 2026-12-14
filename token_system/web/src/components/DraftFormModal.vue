<template>
  <FormModal
    ref="box"
    :open="open"
    :title="title"
    :subtitle="subtitle"
    :label="label"
    :dirty="dirty"
    :guard="guard"
    :wide="wide"
    :resumed="resumed"
    :secret-note="secretNote"
    v-bind="$attrs"
    @close="track.onClose"
    @draft="track.onDraft"
    @stay="track.stay"
  >
    <slot />
    <template v-if="$slots.footer" #footer="slotProps">
      <slot name="footer" v-bind="slotProps" />
    </template>
  </FormModal>
</template>

<script setup>
import { onMounted, onUnmounted, ref, watch } from 'vue'
import FormModal from './FormModal.vue'

defineOptions({ inheritAttrs: false })

const props = defineProps({
  track: { type: Object, required: true },
  open: { type: Boolean, default: false },
  title: { type: String, default: '' },
  subtitle: { type: String, default: '' },
  label: { type: String, default: '' },
  dirty: { type: Boolean, default: false },
  guard: { type: Boolean, default: true },
  wide: { type: Boolean, default: false },
  resumed: { type: Boolean, default: false },
  secretNote: { type: Boolean, default: false },
})

const box = ref(null)

function bind(el) {
  if (props.track?.modal) props.track.modal.value = el
}

onMounted(() => bind(box.value))
watch(box, (el) => bind(el))
onUnmounted(() => {
  if (props.track?.modal?.value === box.value) props.track.modal.value = null
})
</script>
